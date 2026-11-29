package door

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// Scan is one scan a device admitted locally.
type Scan struct {
	ID         string    `json:"id"`
	TicketID   string    `json:"ticketId"`
	Generation int       `json:"generation"`
	ScannedAt  time.Time `json:"scannedAt"`
}

// ScanResult is the server's decision on one uploaded scan.
type ScanResult struct {
	ID     string `json:"id"`
	Result string `json:"result"` // admitted | conflict | rejected | unknown
	// Reason names why a scan the device admitted was rejected: stale (an older generation),
	// cancelled or suspended (review D-d).
	Reason string `json:"reason,omitempty"`
	// First names the entry that counts when the result is a conflict.
	FirstAt   *time.Time `json:"firstAt,omitempty"`
	FirstGate *string    `json:"firstGate,omitempty"`
}

// Rejected device-side reasons a device may report (scans it refused offline).
var deviceReasons = []string{"invalid", "other_event", "expired", "not_yet", "replaced", "cancelled", "suspended", "already", "wrong_day"}

type entry struct {
	id, gate, device string
	at               time.Time
}

// Upload records a device's scans, idempotently by scan id (a scan id seen before returns its
// stored result), in a handful of round trips whatever the batch size (review D-f). The tickets are
// locked first, in id order, and the event's feed counter last, as every feed writer does, so no
// two writers wait on each other in a cycle. The server decides (review D-d): a scan of an older
// generation, or of a cancelled or suspended ticket, is recorded as rejected, never admitted; for
// each ticket the first entry by device time counts and a later one is a conflict. A device time
// is clamped to the device's registration and the present.
func (s *Service) Upload(ctx context.Context, st Staff, eventID, deviceToken string, scans []Scan, rejected map[string]int) ([]ScanResult, error) {
	if err := s.Access(ctx, st, eventID); err != nil {
		return nil, err
	}
	if len(scans) > MaxScans {
		return nil, apperr.New(http.StatusRequestEntityTooLarge, "invalid_request", "At most 200 scans per upload.", false)
	}
	now := s.now()
	results := map[string]ScanResult{}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, st.Org, func(tx pgx.Tx) error {
		deviceID, gate, created, err := s.device(ctx, tx, st, eventID, deviceToken)
		if err != nil {
			return err
		}
		// The device's previous sync (review 27): a scan it says came before a listing counts only
		// if it has not synced since the listing (a synced device knew the ticket was paused).
		var lastSync *time.Time
		if err := tx.QueryRow(ctx, "select last_sync_at from sales.door_devices where id = $1", deviceID).Scan(&lastSync); err != nil {
			return err
		}
		var valid []Scan
		var ticketIDs []string
		for _, sc := range scans {
			if _, err := uuid.Parse(sc.ID); err != nil {
				continue
			}
			if _, err := uuid.Parse(sc.TicketID); err != nil {
				results[sc.ID] = ScanResult{ID: sc.ID, Result: "unknown"}
				continue
			}
			valid = append(valid, sc)
			ticketIDs = append(ticketIDs, sc.TicketID)
		}
		// 1. Lock the tickets in id order.
		type tk struct {
			gen   int
			state string
		}
		known := map[string]tk{}
		rows, err := tx.Query(ctx, "select id::text, generation, state from sales.tickets where event_id = $1 and id = any($2::uuid[]) order by id for update", eventID, ticketIDs)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			var t tk
			if err := rows.Scan(&id, &t.gen, &t.state); err != nil {
				rows.Close()
				return err
			}
			known[id] = t
		}
		rows.Close()
		// 1b. Step 9: listings of these tickets, locked after the tickets (ticket, then listing). A
		// listed ticket is paused; an entry scanned before it was listed (an offline door) still
		// counts, and closes the listing.
		listedAt := map[string]time.Time{}
		listingOf := map[string]string{}
		rows, err = tx.Query(ctx, "select ticket_id::text, id::text, created_at from sales.resale_listings where ticket_id = any($1::uuid[]) and state = 'listed' order by id for update", ticketIDs)
		if err != nil {
			return err
		}
		for rows.Next() {
			var tid, lid string
			var at time.Time
			if err := rows.Scan(&tid, &lid, &at); err != nil {
				rows.Close()
				return err
			}
			listedAt[tid], listingOf[tid] = at, lid
		}
		rows.Close()
		var closeListings, lift []string
		// 2. Scans uploaded before (read under the ticket locks, so a concurrent repeat waits).
		ids := make([]string, 0, len(valid))
		for _, sc := range valid {
			ids = append(ids, sc.ID)
		}
		stored := map[string][2]string{} // id -> result, ticket
		rows, err = tx.Query(ctx, "select id::text, result, coalesce(reason, ''), ticket_id::text from sales.ticket_scans where id = any($1::uuid[])", ids)
		if err != nil {
			return err
		}
		reasons := map[string]string{}
		for rows.Next() {
			var id, res, reason, ticket string
			if err := rows.Scan(&id, &res, &reason, &ticket); err != nil {
				rows.Close()
				return err
			}
			stored[id] = [2]string{res, ticket}
			reasons[id] = reason
		}
		rows.Close()
		// 3. The admitted entries of these tickets.
		first := map[string]entry{}
		rows, err = tx.Query(ctx, "select ticket_id::text, id::text, scanned_at, gate, device_id::text from sales.ticket_scans where ticket_id = any($1::uuid[]) and result = 'admitted'", ticketIDs)
		if err != nil {
			return err
		}
		for rows.Next() {
			var t string
			var e entry
			if err := rows.Scan(&t, &e.id, &e.at, &e.gate, &e.device); err != nil {
				rows.Close()
				return err
			}
			first[t] = e
		}
		rows.Close()
		// 4. Decide, earliest device time first per ticket.
		slices.SortFunc(valid, func(a, b Scan) int {
			if c := strings.Compare(a.TicketID, b.TicketID); c != 0 {
				return c
			}
			return a.ScannedAt.Compare(b.ScannedAt)
		})
		var ins struct {
			ids, tickets, results, reasons []string
			gens                           []int32
			ats                            []time.Time
		}
		var displaced []string
		var feed []tickets.FeedRow
		for _, sc := range valid {
			if prev, ok := stored[sc.ID]; ok {
				r := ScanResult{ID: sc.ID, Result: prev[0], Reason: reasons[sc.ID]}
				if prev[0] == "conflict" {
					if e, ok := first[prev[1]]; ok {
						at, g := e.at, e.gate
						r.FirstAt, r.FirstGate = &at, &g
					}
				}
				results[sc.ID] = r
				continue
			}
			t, ok := known[sc.TicketID]
			if !ok {
				results[sc.ID] = ScanResult{ID: sc.ID, Result: "unknown"}
				continue
			}
			at := sc.ScannedAt.UTC()
			if at.IsZero() || at.After(now) {
				at = now.UTC()
			}
			if at.Before(created) {
				at = created.UTC()
			}
			g := sc.Generation
			if g < 1 || g > 65535 {
				g = t.gen
			}
			gg := g
			reason := ""
			if la, listed := listedAt[sc.TicketID]; listed && t.state == tickets.Suspended && g >= t.gen {
				if at.Before(la) && (lastSync == nil || !lastSync.After(la)) {
					// Admitted before it was listed: the listing closes and the ticket is valid again.
					closeListings = append(closeListings, listingOf[sc.TicketID])
					lift = append(lift, sc.TicketID)
					delete(listedAt, sc.TicketID)
					t.state = tickets.Valid
					known[sc.TicketID] = t
					lg := t.gen
					feed = append(feed, tickets.FeedRow{Kind: "lifted", TicketID: sc.TicketID, Generation: &lg, Data: map[string]any{"reason": "admitted_before_listing"}})
				} else {
					reason = "listed"
				}
			}
			// Review 4: an older generation is "stale" (replaced) whatever else is true of the ticket.
			switch {
			case g < t.gen:
				reason = "stale"
			case reason != "":
			case t.state == tickets.Cancelled:
				reason = "cancelled"
			case t.state == tickets.Suspended:
				reason = "suspended"
			}
			add := func(result, reason string) {
				ins.ids, ins.tickets, ins.results, ins.reasons = append(ins.ids, sc.ID), append(ins.tickets, sc.TicketID), append(ins.results, result), append(ins.reasons, reason)
				ins.gens, ins.ats = append(ins.gens, int32(g)), append(ins.ats, at)
			}
			scanData := map[string]any{"at": at, "gate": gate, "device": deviceID, "scan": sc.ID}
			if reason != "" {
				add("rejected", reason)
				scansC.Inc()
				results[sc.ID] = ScanResult{ID: sc.ID, Result: "rejected", Reason: reason}
				feed = append(feed, tickets.FeedRow{Kind: "conflict", TicketID: sc.TicketID, Generation: &gg, Data: map[string]any{"reason": "late_revoked", "why": reason, "dup": scanData}})
				continue
			}
			f, has := first[sc.TicketID]
			switch {
			case !has:
				add("admitted", "")
				first[sc.TicketID] = entry{id: sc.ID, gate: gate, device: deviceID, at: at}
				results[sc.ID] = ScanResult{ID: sc.ID, Result: "admitted"}
				feed = append(feed, tickets.FeedRow{Kind: "entry", TicketID: sc.TicketID, Generation: &gg, Data: scanData})
			case at.Before(f.at):
				// First by device time though it arrives later: it takes the first place.
				displaced = append(displaced, f.id)
				add("admitted", "")
				first[sc.TicketID] = entry{id: sc.ID, gate: gate, device: deviceID, at: at}
				results[sc.ID] = ScanResult{ID: sc.ID, Result: "admitted"}
				conflictsC.Inc()
				feed = append(feed, tickets.FeedRow{Kind: "entry", TicketID: sc.TicketID, Generation: &gg, Data: scanData},
					tickets.FeedRow{Kind: "conflict", TicketID: sc.TicketID, Generation: &gg, Data: map[string]any{"first": scanData,
						"dup": map[string]any{"at": f.at, "gate": f.gate, "device": f.device, "scan": f.id}}})
			default:
				add("conflict", "")
				conflictsC.Inc()
				fa, fg := f.at, f.gate
				results[sc.ID] = ScanResult{ID: sc.ID, Result: "conflict", FirstAt: &fa, FirstGate: &fg}
				feed = append(feed, tickets.FeedRow{Kind: "conflict", TicketID: sc.TicketID, Generation: &gg, Data: map[string]any{
					"first": map[string]any{"at": f.at, "gate": f.gate, "device": f.device, "scan": f.id}, "dup": scanData}})
			}
			scansC.Inc()
		}
		// 5. Writes: the displaced entries first (the unique index on admitted), then every new scan
		// in one insert, then the feed rows with one sequence allocation.
		if len(displaced) > 0 {
			if _, err := tx.Exec(ctx, "update sales.ticket_scans set result = 'conflict' where id = any($1::uuid[])", displaced); err != nil {
				return err
			}
		}
		if len(ins.ids) > 0 {
			if _, err := tx.Exec(ctx, `insert into sales.ticket_scans (organiser_id, id, event_id, ticket_id, generation, device_id, gate, scanned_at, result, reason)
				select $1, u.id::uuid, $2, u.ticket::uuid, u.gen, $3, $4, u.at, u.result, nullif(u.reason, '')
				from unnest($5::text[], $6::text[], $7::int[], $8::timestamptz[], $9::text[], $10::text[]) as u(id, ticket, gen, at, result, reason)`,
				st.Org, eventID, deviceID, gate, ins.ids, ins.tickets, ins.gens, ins.ats, ins.results, ins.reasons); err != nil {
				return err
			}
		}
		if len(closeListings) > 0 {
			if _, err := tx.Exec(ctx, `update sales.resale_listings set state = 'closed', end_reason = 'admitted', ended_at = now(), updated_at = now()
				where id = any($1::uuid[]) and state = 'listed'`, closeListings); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "update sales.tickets set state = 'valid', updated_at = now() where id = any($1::uuid[]) and state = 'suspended'", lift); err != nil {
				return err
			}
			listingsClosed.Add(int64(len(closeListings)))
		}
		if _, err := tickets.FeedManyTx(ctx, tx, st.Org, eventID, feed); err != nil {
			return err
		}
		// Scans the device refused offline, counted by reason.
		clean := map[string]int{}
		for k, v := range rejected {
			if slices.Contains(deviceReasons, k) && v > 0 && v < 100000 {
				clean[k] = v
			}
		}
		_, err = tx.Exec(ctx, `update sales.door_devices d set last_sync_at = now(), rejected = (
			select coalesce(jsonb_object_agg(k, v), '{}'::jsonb) from (
				select k, sum(v)::int as v from (
					select key as k, value::int as v from jsonb_each_text(d.rejected)
					union all select key, value::int from jsonb_each_text($2::jsonb)) a group by k) b)
			where id = $1`, deviceID, clean)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]ScanResult, 0, len(scans))
	for _, sc := range scans {
		if r, ok := results[sc.ID]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}
