// Package door serves the organiser's door devices (step 7; G2, O5): access for the event's own
// door staff, device registration, the sync package (manifest pages and the event's door feed
// since a cursor, with the server time) and the idempotent upload of scans, where the first entry
// by device time wins and a later one is a recorded conflict (design D6 to D8).
package door

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// Roles that may run a door (A3): owner, admin and box office.
var DoorRoles = []string{"owner", "admin", "box_office"}

// Limits of one call.
const (
	ManifestPage = 2000
	FeedPage     = 1000
	MaxScans     = 200
)

// Service is the door side of the core.
type Service struct {
	Pool  *pgxpool.Pool
	Snaps checkout.SnapshotSource
	Now   func() time.Time
	// Anytime opens the door outside the event's window (previews and local development, whose
	// e2e suite scans sample events months ahead; never production). Review D-c.
	Anytime bool
	// DeviceKey signs device tokens (review D-d).
	DeviceKey []byte
}

// Door window (review D-c): a door syncs and uploads from a week before the event starts until a
// day after it ends; the manifest (with holder names) is not served outside it.
const (
	WindowBefore = 7 * 24 * time.Hour
	WindowAfter  = 24 * time.Hour
)

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

var (
	syncC          = metrics.NewCounter("eps_door_syncs_total", "Door sync calls served.")
	scansC         = metrics.NewCounter("eps_door_scans_total", "Scans uploaded by door devices (new ones).")
	conflictsC     = metrics.NewCounter("eps_door_conflicts_total", "Duplicate entries recorded as conflicts.")
	listingsClosed = metrics.NewCounter("eps_resale_listings_closed_by_entry_total", "Resale listings closed because the ticket was admitted before it was listed.")
)

// Staff is the caller as the door sees it.
type Staff struct {
	Org  string
	Role string
	Sub  string
}

func notFound() *apperr.Problem {
	return apperr.New(http.StatusNotFound, "EPS-EVENT-NOT-FOUND", "Event not found.", false)
}

// Access checks that the caller is door staff of the event's organiser. Another organiser's staff,
// or a role without door rights, get "not found" and no event data.
func (s *Service) Access(ctx context.Context, st Staff, eventID string) error {
	return s.access(ctx, st, eventID, false)
}

// access is Access; anytime skips the door window (Studio's summary and revocation).
func (s *Service) access(ctx context.Context, st Staff, eventID string, anytime bool) error {
	if st.Org == "" || !slices.Contains(DoorRoles, st.Role) {
		return notFound()
	}
	if _, err := uuid.Parse(eventID); err != nil {
		return notFound()
	}
	snap, err := s.Snaps.Load(ctx, eventID)
	if err != nil || snap == nil {
		// Off sale: a ticket of the event (under the caller's own scope) proves it is theirs and
		// names the snapshot its window comes from.
		var v *int
		if err := db.WithTx(ctx, s.Pool, db.RoleCore, st.Org, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "select max(snapshot_version) from sales.tickets where event_id = $1", eventID).Scan(&v)
		}); err != nil {
			return err
		}
		if v == nil {
			return notFound()
		}
		if snap, err = s.Snaps.LoadVersion(ctx, eventID, *v); err != nil || snap == nil {
			return notFound()
		}
	}
	if snap.OrganiserID != st.Org {
		return notFound()
	}
	if !s.Anytime && !anytime {
		start, err1 := time.Parse(time.RFC3339, snap.Event.StartsAt)
		end, err2 := time.Parse(time.RFC3339, snap.Event.EndsAt)
		now := s.now()
		if err1 != nil || err2 != nil || now.Before(start.Add(-WindowBefore)) || now.After(end.Add(WindowAfter)) {
			return apperr.New(http.StatusForbidden, "EPS-DOOR-CLOSED", "The door opens a week before the event and closes a day after it.", false).
				With("opensAt", start.Add(-WindowBefore).UTC().Format(time.RFC3339))
		}
	}
	return nil
}

// ManifestItem is one ticket of the event as the door knows it (no personal data except the name
// the holder gave for a named ticket).
type ManifestItem struct {
	TicketID   string     `json:"t"`
	ProductID  string     `json:"p"`
	Generation int        `json:"g"`
	State      string     `json:"s"`
	Name       *string    `json:"n,omitempty"`
	Day        *string    `json:"d,omitempty"`
	EntryAt    *time.Time `json:"ea,omitempty"`
	EntryGate  *string    `json:"eg,omitempty"`
}

// FeedRow is one row of the event's door feed.
type FeedRow struct {
	Seq        int64          `json:"seq"`
	Kind       string         `json:"kind"`
	TicketID   string         `json:"ticketId"`
	Generation *int           `json:"generation,omitempty"`
	Data       map[string]any `json:"data"`
	At         time.Time      `json:"at"`
	// Name is the ticket's current holder name on manifest rows (read from the ticket, never
	// stored in the append-only feed: review D-c).
	Name *string `json:"name,omitempty"`
}

// Sync is the answer of a door sync.
type Sync struct {
	ServerTime   time.Time      `json:"serverTime"`
	EventID      string         `json:"eventId"`
	Cursor       int64          `json:"cursor"`
	More         bool           `json:"more"`
	Feed         []FeedRow      `json:"feed"`
	Manifest     []ManifestItem `json:"manifest,omitempty"`
	ManifestNext string         `json:"manifestNext,omitempty"`
	// DeviceToken is the device\'s renewed token (review D-d).
	DeviceToken          string                   `json:"deviceToken"`
	DeviceTokenExpiresAt time.Time                `json:"deviceTokenExpiresAt"`
	Products             map[string]snapshot.L10n `json:"products,omitempty"`
	Event                *EventInfo               `json:"event,omitempty"`
}

// EventInfo is what the door page shows about the event.
type EventInfo struct {
	Name     snapshot.L10n `json:"name"`
	StartsAt string        `json:"startsAt"`
	EndsAt   string        `json:"endsAt"`
	Timezone string        `json:"timezone"`
}

// SyncRequest is a door sync: the feed after `since`; with manifest set, a manifest page after the
// ticket id `manifestAfter` ("" for the first) and the current cursor to continue from.
type SyncRequest struct {
	Since         int64
	Manifest      bool
	ManifestAfter string
	DeviceToken   string
}

// Sync answers a door device: the event's feed rows after its cursor in order (at most FeedPage,
// `more` when there are others) and, while it prepares, the manifest a page at a time.
func (s *Service) Sync(ctx context.Context, st Staff, eventID string, r SyncRequest) (*Sync, error) {
	if err := s.Access(ctx, st, eventID); err != nil {
		return nil, err
	}
	out := &Sync{EventID: eventID, Feed: []FeedRow{}}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, st.Org, func(tx pgx.Tx) error {
		deviceID, _, _, err := s.device(ctx, tx, st, eventID, r.DeviceToken)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "update sales.door_devices set last_sync_at = now() where id = $1", deviceID); err != nil {
			return err
		}
		until := s.now().Add(DeviceTokenLife)
		out.DeviceToken, out.DeviceTokenExpiresAt = s.deviceToken(deviceID, eventID, st.Sub, until), until.UTC()
		if r.Manifest {
			// The cursor is read before the page, so a change made while the device pages through
			// the manifest is in its feed afterwards (applying it twice is harmless).
			if err := tx.QueryRow(ctx, "select coalesce((select seq from sales.door_counters where event_id = $1), 0)", eventID).Scan(&out.Cursor); err != nil {
				return err
			}
			after := r.ManifestAfter
			if _, err := uuid.Parse(after); err != nil {
				after = "00000000-0000-0000-0000-000000000000"
			}
			rows, err := tx.Query(ctx, `select t.id::text, t.product_id::text, t.generation, t.state, t.holder_name, coalesce(to_char(t.picked_day, 'YYYY-MM-DD'), nullif(substring(t.instance_id from '@([0-9]{4}-[0-9]{2}-[0-9]{2})'), '')), a.scanned_at, a.gate
				from sales.tickets t left join sales.ticket_scans a on a.organiser_id = t.organiser_id and a.ticket_id = t.id and a.result = 'admitted'
				where t.event_id = $1 and t.id > $2 order by t.id limit $3`, eventID, after, ManifestPage+1)
			if err != nil {
				return err
			}
			for rows.Next() {
				var m ManifestItem
				if err := rows.Scan(&m.TicketID, &m.ProductID, &m.Generation, &m.State, &m.Name, &m.Day, &m.EntryAt, &m.EntryGate); err != nil {
					rows.Close()
					return err
				}
				out.Manifest = append(out.Manifest, m)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if len(out.Manifest) > ManifestPage {
				out.Manifest = out.Manifest[:ManifestPage]
				out.ManifestNext = out.Manifest[ManifestPage-1].TicketID
			}
			if out.Manifest == nil {
				out.Manifest = []ManifestItem{}
			}
			return nil
		}
		rows, err := tx.Query(ctx, `select f.seq, f.kind, f.ticket_id::text, f.generation, f.data, f.at, case when f.kind = 'manifest' then t.holder_name end
			from sales.door_feed f join sales.tickets t on t.organiser_id = f.organiser_id and t.id = f.ticket_id
			where f.event_id = $1 and f.seq > $2 order by f.seq limit $3`, eventID, max(r.Since, 0), FeedPage+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var f FeedRow
			var raw []byte
			if err := rows.Scan(&f.Seq, &f.Kind, &f.TicketID, &f.Generation, &raw, &f.At, &f.Name); err != nil {
				return err
			}
			_ = json.Unmarshal(raw, &f.Data)
			out.Feed = append(out.Feed, f)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(out.Feed) > FeedPage {
			out.Feed, out.More = out.Feed[:FeedPage], true
		}
		out.Cursor = max(r.Since, 0)
		if n := len(out.Feed); n > 0 {
			out.Cursor = out.Feed[n-1].Seq
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if r.Manifest && r.ManifestAfter == "" {
		if snap, err := s.Snaps.Load(ctx, eventID); err == nil && snap != nil {
			out.Event = &EventInfo{Name: snap.Event.Name, StartsAt: snap.Event.StartsAt, EndsAt: snap.Event.EndsAt, Timezone: snap.Timezone}
			out.Products = map[string]snapshot.L10n{}
			for _, p := range snap.Products {
				out.Products[p.ProductID] = p.Name
			}
		}
	}
	syncC.Inc()
	out.ServerTime = s.now().UTC()
	return out, nil
}
