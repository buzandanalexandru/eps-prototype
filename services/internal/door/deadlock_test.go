package door_test

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/door"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// Regression of repro_deadlock_test.go (review D-f): an upload used to lock ticket A, then the
// event's feed counter, then ticket B, deadlocking with any writer that locked B and then wrote
// the feed. Uploads now lock their tickets first and the counter last, like every feed writer.
func TestUploadDoesNotDeadlockWithFeedWriter(t *testing.T) {
	x := setup(t)
	ctx := context.Background()
	ids := x.ticketsFor(t, 2)
	sort.Strings(ids)
	a, b := ids[0], ids[1]
	dev := x.device(t, "Gate A")
	st := x.staff("box_office")
	locked := make(chan struct{})
	upErr := make(chan error, 1)
	txErr := db.WithTx(ctx, x.Pool, db.RoleCore, x.sale.Org, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "select 1 from sales.tickets where id = $1 for update", b); err != nil {
			return err
		}
		close(locked)
		go func() {
			_, err := x.door.Upload(ctx, st, x.sale.Event, dev, []door.Scan{
				{ID: uuid.NewString(), TicketID: a, Generation: 1, ScannedAt: time.Now()},
				{ID: uuid.NewString(), TicketID: b, Generation: 1, ScannedAt: time.Now()},
			}, nil)
			upErr <- err
		}()
		time.Sleep(1500 * time.Millisecond) // the upload holds A and the counter, waits for B
		g := 1
		_, err := tickets.FeedTx(ctx, tx, x.sale.Org, x.sale.Event, "manifest", b, &g, map[string]any{"named": true})
		return err
	})
	<-locked
	uerr := <-upErr
	t.Logf("feed writer: %v", txErr)
	t.Logf("upload: %v", uerr)
	if txErr != nil || uerr != nil {
		t.Fatalf("deadlock: writer=%v upload=%v", txErr, uerr)
	}
}
