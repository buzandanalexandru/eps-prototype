package door

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
)

// DeviceTokenLife is how long a device token lasts; every sync renews it (review D-d).
const DeviceTokenLife = 24 * time.Hour

// Device is a registered door device and its token.
type Device struct {
	ID        string    `json:"deviceId"`
	EventID   string    `json:"eventId"`
	Gate      string    `json:"gate"`
	Token     string    `json:"deviceToken"`
	ExpiresAt time.Time `json:"deviceTokenExpiresAt"`
}

func deniedDevice() *apperr.Problem {
	return apperr.New(http.StatusUnauthorized, "EPS-DOOR-DEVICE", "This device is not prepared for this event, or it was revoked. Prepare it again.", false)
}

func (s *Service) mac(body string) string {
	m := hmac.New(sha256.New, append([]byte("eps-door-device:"), s.DeviceKey...))
	m.Write([]byte(body))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// deviceToken signs a token for a device of an event, bound to the staff member who prepared it.
func (s *Service) deviceToken(deviceID, eventID, sub string, until time.Time) string {
	body := base64.RawURLEncoding.EncodeToString([]byte(deviceID + "|" + eventID + "|" + sub + "|" + strconv.FormatInt(until.Unix(), 10)))
	return body + "." + s.mac(body)
}

// device checks a device token for the caller and event and returns the device's id and gate:
// signed by this environment, not expired, the same event and staff member, and not revoked.
func (s *Service) device(ctx context.Context, tx pgx.Tx, st Staff, eventID, token string) (string, string, time.Time, error) {
	body, sig, ok := strings.Cut(token, ".")
	if !ok || len(token) > 600 || len(s.DeviceKey) == 0 || !hmac.Equal([]byte(sig), []byte(s.mac(body))) {
		return "", "", time.Time{}, deniedDevice()
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return "", "", time.Time{}, deniedDevice()
	}
	f := strings.Split(string(raw), "|")
	if len(f) != 4 || f[1] != eventID || f[2] != st.Sub {
		return "", "", time.Time{}, deniedDevice()
	}
	exp, err := strconv.ParseInt(f[3], 10, 64)
	if err != nil || !s.now().Before(time.Unix(exp, 0)) {
		return "", "", time.Time{}, deniedDevice()
	}
	var gate string
	var created time.Time
	var revoked *time.Time
	if err := tx.QueryRow(ctx, "select gate, created_at, revoked_at from sales.door_devices where id = $1 and event_id = $2", f[0], eventID).Scan(&gate, &created, &revoked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", time.Time{}, deniedDevice()
		}
		return "", "", time.Time{}, err
	}
	if revoked != nil {
		return "", "", time.Time{}, deniedDevice()
	}
	return f[0], gate, created, nil
}

// Register records a door device for an event at a gate and gives it a token (review D-d).
func (s *Service) Register(ctx context.Context, st Staff, eventID, gate string) (*Device, error) {
	if err := s.Access(ctx, st, eventID); err != nil {
		return nil, err
	}
	gate = strings.Join(strings.Fields(gate), " ")
	if gate == "" || utf8.RuneCountInString(gate) > 40 {
		return nil, apperr.New(http.StatusUnprocessableEntity, "invalid_request", "Name the gate (at most 40 characters).", false)
	}
	until := s.now().Add(DeviceTokenLife)
	d := &Device{ID: uuid.NewString(), EventID: eventID, Gate: gate, ExpiresAt: until.UTC()}
	d.Token = s.deviceToken(d.ID, eventID, st.Sub, until)
	err := db.WithTx(ctx, s.Pool, db.RoleCore, st.Org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "insert into sales.door_devices (id, organiser_id, event_id, gate, created_by) values ($1, $2, $3, $4, $5)", d.ID, st.Org, eventID, gate, st.Sub)
		return err
	})
	return d, err
}

// Revoke stops a device of the event at once (Studio, owner or admin).
func (s *Service) Revoke(ctx context.Context, st Staff, eventID, deviceID string) error {
	if st.Role != "owner" && st.Role != "admin" {
		return notFound()
	}
	if err := s.access(ctx, st, eventID, true); err != nil {
		return err
	}
	if _, err := uuid.Parse(deviceID); err != nil {
		return notFound()
	}
	return db.WithTx(ctx, s.Pool, db.RoleCore, st.Org, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "update sales.door_devices set revoked_at = coalesce(revoked_at, now()), revoked_by = coalesce(revoked_by, $3) where id = $1 and event_id = $2", deviceID, eventID, st.Sub)
		if err == nil && tag.RowsAffected() == 0 {
			return apperr.New(http.StatusNotFound, "EPS-DOOR-DEVICE", "No such device.", false)
		}
		return err
	})
}

// DeviceSummary is one device as Studio lists it.
type DeviceSummary struct {
	ID         string         `json:"deviceId"`
	Gate       string         `json:"gate"`
	CreatedBy  string         `json:"createdBy"`
	CreatedAt  time.Time      `json:"createdAt"`
	LastSyncAt *time.Time     `json:"lastSyncAt,omitempty"`
	RevokedAt  *time.Time     `json:"revokedAt,omitempty"`
	Stale      bool           `json:"stale"`
	Rejected   map[string]int `json:"rejected"`
}

// Summary is the organiser's door summary of an event.
type Summary struct {
	Entries          int             `json:"entries"`
	Conflicts        int             `json:"conflicts"`
	RejectedOnServer map[string]int  `json:"rejectedOnServer"`
	RejectedOnDevice map[string]int  `json:"rejectedOnDevice"`
	Devices          []DeviceSummary `json:"devices"`
}

// StaleAfter is when a device that has not synced counts as stale.
const StaleAfter = 10 * time.Minute

// Summary counts the event's entries, conflicts and rejected scans and lists its devices (Studio;
// owner, admin and box office; open outside the door window).
func (s *Service) Summary(ctx context.Context, st Staff, eventID string) (*Summary, error) {
	if err := s.access(ctx, st, eventID, true); err != nil {
		return nil, err
	}
	out := &Summary{RejectedOnServer: map[string]int{}, RejectedOnDevice: map[string]int{}, Devices: []DeviceSummary{}}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, st.Org, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "select result, coalesce(reason, ''), count(*) from sales.ticket_scans where event_id = $1 group by 1, 2", eventID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var res, reason string
			var n int
			if err := rows.Scan(&res, &reason, &n); err != nil {
				rows.Close()
				return err
			}
			switch res {
			case "admitted":
				out.Entries += n
			case "conflict":
				out.Conflicts += n
			default:
				out.RejectedOnServer[reason] += n
			}
		}
		rows.Close()
		rows, err = tx.Query(ctx, "select id::text, gate, created_by, created_at, last_sync_at, revoked_at, rejected from sales.door_devices where event_id = $1 order by created_at desc limit 200", eventID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d DeviceSummary
			if err := rows.Scan(&d.ID, &d.Gate, &d.CreatedBy, &d.CreatedAt, &d.LastSyncAt, &d.RevokedAt, &d.Rejected); err != nil {
				return err
			}
			if d.Rejected == nil {
				d.Rejected = map[string]int{}
			}
			for k, v := range d.Rejected {
				out.RejectedOnDevice[k] += v
			}
			d.Stale = d.RevokedAt == nil && (d.LastSyncAt == nil || s.now().Sub(*d.LastSyncAt) > StaleAfter)
			out.Devices = append(out.Devices, d)
		}
		return rows.Err()
	})
	return out, err
}
