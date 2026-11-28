package door_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/door"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

func codeOf(err error) string {
	var p *apperr.Problem
	if errors.As(err, &p) {
		return p.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// Review D-d: sync and upload need the device's token, bound to its event and staff member; a
// revoked device is refused at once; another staff member cannot use someone's token.
func TestDeviceTokens(t *testing.T) {
	x := setup(t)
	ctx := context.Background()
	ids := x.ticketsFor(t, 1)
	st := x.staff("box_office")
	tok := x.device(t, "Gate A")
	if _, err := x.door.Sync(ctx, st, x.sale.Event, door.SyncRequest{DeviceToken: tok}); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]string{"none": "", "garbage": "abc.def", "tampered": tok[:len(tok)-2] + "AA"} {
		if _, err := x.door.Sync(ctx, st, x.sale.Event, door.SyncRequest{DeviceToken: bad}); codeOf(err) != "EPS-DOOR-DEVICE" {
			t.Fatalf("%s token: %v", name, err)
		}
	}
	other := door.Staff{Org: x.sale.Org, Role: "box_office", Sub: "staff-2"}
	if _, err := x.door.Sync(ctx, other, x.sale.Event, door.SyncRequest{DeviceToken: tok}); codeOf(err) != "EPS-DOOR-DEVICE" {
		t.Fatalf("another staff member's use: %v", err)
	}
	sum, err := x.door.Summary(ctx, x.staff("owner"), x.sale.Event)
	if err != nil || len(sum.Devices) != 1 {
		t.Fatalf("summary: %+v %v", sum, err)
	}
	if err := x.door.Revoke(ctx, x.staff("box_office"), x.sale.Event, sum.Devices[0].ID); err == nil {
		t.Fatal("box office revoked a device (owner or admin only)")
	}
	if err := x.door.Revoke(ctx, x.staff("owner"), x.sale.Event, sum.Devices[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := x.door.Upload(ctx, st, x.sale.Event, tok, []door.Scan{{ID: uuid.NewString(), TicketID: ids[0], Generation: 1, ScannedAt: t0}}, nil); codeOf(err) != "EPS-DOOR-DEVICE" {
		t.Fatalf("revoked device uploaded: %v", err)
	}
}

// Review D-d: the server decides. A scan the device admitted offline of an older generation, a
// cancelled or a suspended ticket is recorded as rejected (never an entry), the devices read a
// late_revoked conflict, and the device's own refusals are counted by reason for the organiser.
func TestServerRejectsLateRevokedScans(t *testing.T) {
	x := setup(t)
	ctx := context.Background()
	ids := x.ticketsFor(t, 3)
	tix := x.tix
	if _, err := tix.Reissue(ctx, x.sale.Org, ids[0], 1, tickets.Change{Reason: "transferred", HolderKind: "account", HolderID: "u2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tix.Reissue(ctx, x.sale.Org, ids[1], 1, tickets.Change{Reason: "cancelled", Cancel: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.Pool.Exec(ctx, "update sales.tickets set state = 'suspended' where id = $1", ids[2]); err != nil {
		t.Fatal(err)
	}
	tok := x.device(t, "Gate A")
	st := x.staff("box_office")
	res, err := x.door.Upload(ctx, st, x.sale.Event, tok, []door.Scan{
		{ID: uuid.NewString(), TicketID: ids[0], Generation: 1, ScannedAt: t0},
		{ID: uuid.NewString(), TicketID: ids[1], Generation: 2, ScannedAt: t0},
		{ID: uuid.NewString(), TicketID: ids[2], Generation: 1, ScannedAt: t0},
	}, map[string]int{"expired": 3, "invalid": 1, "bogus": 9})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{ids[0]: "stale", ids[1]: "cancelled", ids[2]: "suspended"}
	byID := map[string]string{}
	for _, r := range res {
		if r.Result != "rejected" {
			t.Fatalf("result %+v, want rejected", r)
		}
		byID[r.ID] = r.Reason
	}
	if len(byID) != 3 {
		t.Fatalf("%d results", len(byID))
	}
	var admitted int
	_ = x.Pool.QueryRow(ctx, "select count(*) from sales.ticket_scans where event_id = $1 and result = 'admitted'", x.sale.Event).Scan(&admitted)
	if admitted != 0 {
		t.Fatalf("%d entries recorded for rejected tickets", admitted)
	}
	sum, _ := x.door.Summary(ctx, x.staff("owner"), x.sale.Event)
	for _, reason := range want {
		if sum.RejectedOnServer[reason] != 1 {
			t.Fatalf("summary %+v misses %s", sum.RejectedOnServer, reason)
		}
	}
	if sum.RejectedOnDevice["expired"] != 3 || sum.RejectedOnDevice["invalid"] != 1 || sum.RejectedOnDevice["bogus"] != 0 {
		t.Fatalf("device refusals %+v", sum.RejectedOnDevice)
	}
}

// Review D-c: outside its window (a week before the start to a day after the end) the door of an
// event serves no sync, manifest or upload.
func TestDoorWindow(t *testing.T) {
	x := setup(t)
	ctx := context.Background()
	x.ticketsFor(t, 1)
	closed := &door.Service{Pool: x.Pool, Snaps: x.Store, DeviceKey: []byte("device-key")} // the sample event is in July 2027
	if _, err := closed.Register(ctx, x.staff("owner"), x.sale.Event, "Gate A"); codeOf(err) != "EPS-DOOR-CLOSED" {
		t.Fatalf("register months ahead: %v", err)
	}
	inside := &door.Service{Pool: x.Pool, Snaps: x.Store, DeviceKey: []byte("device-key"), Now: func() time.Time { return time.Date(2027, 7, 15, 20, 0, 0, 0, time.UTC) }}
	if _, err := inside.Register(ctx, x.staff("owner"), x.sale.Event, "Gate A"); err != nil {
		t.Fatalf("register on the event day: %v", err)
	}
}

// Review D-f: entries per second for one event, uploads of 200 scans (recorded in design.md).
func TestUploadThroughput(t *testing.T) {
	if testing.Short() {
		t.Skip("throughput")
	}
	x := setup(t)
	ctx := context.Background()
	x.sale = x.NewSale(t, 1000, 100)
	all := x.ticketsFor(t, 600)
	tok := x.device(t, "Gate A")
	st := x.staff("box_office")
	start := time.Now()
	for i := 0; i < len(all); i += 200 {
		var batch []door.Scan
		for _, id := range all[i:min(i+200, len(all))] {
			batch = append(batch, door.Scan{ID: uuid.NewString(), TicketID: id, Generation: 1, ScannedAt: t0})
		}
		if _, err := x.door.Upload(ctx, st, x.sale.Event, tok, batch, nil); err != nil {
			t.Fatal(err)
		}
	}
	d := time.Since(start)
	t.Logf("door uploads: %d entries in %v = %.0f entries/s for one event (batches of 200, local testcontainers)", len(all), d, float64(len(all))/d.Seconds())
}
