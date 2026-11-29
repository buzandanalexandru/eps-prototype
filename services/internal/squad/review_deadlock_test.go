// Review regression tests (step 8 review, PR #10).
package squad_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/wallet"
)

// R4: Complete locks the seat order, then (squadTouchTx) the squad row; Join/Settle/Cover/Leave/
// Release lock the squad row, then the seat order. Run the two orders against each other.
func TestReviewCompleteVersusSquadLockOrder(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 2)
	j := r.join(t, salestest.Buyer(), r.links(t, leader, c.Squad.ID)[2], "F")
	ctx := context.Background()
	hold := make(chan struct{})
	release := make(chan struct{})
	txErr := make(chan error, 1)
	go func() {
		txErr <- db.WithTx(ctx, r.env.Pool, db.RoleCore, r.sale.Org, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "select 1 from sales.squads where id = $1 for update", c.Squad.ID); err != nil {
				return err
			}
			close(hold)
			<-release
			_, err := tx.Exec(ctx, "select 1 from sales.orders where id = $1 for update", j.OrderID) // as HandOverTx / endTx do
			return err
		})
	}()
	<-hold
	done := make(chan error, 1)
	go func() {
		_, err := r.env.Svc.Complete(ctx, r.sale.Org, j.OrderID, "pay-x", "test", nil)
		done <- err
	}()
	time.Sleep(300 * time.Millisecond) // Complete now holds the order row and waits on the squad row
	close(release)
	e1, e2 := <-txErr, <-done
	t.Logf("squad-first tx: %v / Complete: %v", e1, e2)
	if e1 != nil || e2 != nil {
		t.Fatalf("lock-order inversion: one side aborted")
	}
}

func isDeadlock(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && (pe.Code == "40P01" || pe.Code == "55P03")
}

func (r *rig) topUp(t *testing.T, owner string, amount int64) {
	t.Helper()
	ctx := context.Background()
	if err := db.WithTx(ctx, r.env.Pool, db.RoleCore, r.sale.Org, func(tx pgx.Tx) error {
		bal, err := wallet.AccountTx(ctx, tx, r.sale.Org, wallet.FanBalance, owner, "RON")
		if err != nil {
			return err
		}
		clr, err := wallet.AccountTx(ctx, tx, r.sale.Org, wallet.PSPClearing, "a", "RON")
		if err != nil {
			return err
		}
		_, err = wallet.PostTx(ctx, tx, r.sale.Org, "topup", "test", "test top-up", "RON", []wallet.Line{{AccountID: clr, AmountMinor: -amount}, {AccountID: bal, AmountMinor: amount}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// Review D-a: a wallet payment of a seat at the deadline runs against the squad's settle; both take
// the squad row first, so neither aborts on a deadlock, and the seat ends paid or released, never both.
func TestReviewWalletPayAtTheDeadline(t *testing.T) {
	r := newRig(t, 100)
	ws := &wallet.Service{Pool: r.env.Pool, Redis: r.env.Redis, Checkout: r.env.Svc}
	for i := 0; i < 6; i++ {
		leader, c := r.active(t, 2)
		friend := salestest.Buyer()
		r.topUp(t, friend.ID, 100000)
		j := r.join(t, friend, r.links(t, leader, c.Squad.ID)[2], "F")
		o := r.details(t, j.OrderID)
		if _, err := r.env.Pool.Exec(context.Background(), "update sales.squads set deadline = now(), check_at = now() where id = $1", c.Squad.ID); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var payErr, settleErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, payErr = ws.PayOrder(context.Background(), friend, o, "wallet-key-"+o.ID[:8])
		}()
		go func() {
			defer wg.Done()
			settleErr = r.svc.Settle(context.Background(), r.sale.Org, c.Squad.ID)
		}()
		wg.Wait()
		if isDeadlock(payErr) || isDeadlock(settleErr) || settleErr != nil {
			t.Fatalf("round %d: pay %v, settle %v", i, payErr, settleErr)
		}
		st := r.order(t, o.ID).State
		if st != checkout.Paid && st != checkout.Issued && st != checkout.Held {
			t.Fatalf("round %d: seat order %s (pay %v)", i, st, payErr)
		}
	}
}

// Review D-a: a late success for a friend's seat order runs against another friend taking the seat;
// exactly one wins: the first is paid and the join refused, or the join wins and the payment is refunded.
func TestReviewLateSuccessVersusJoin(t *testing.T) {
	r := newRig(t, 100)
	for i := 0; i < 6; i++ {
		leader, c := r.active(t, 2)
		link := r.links(t, leader, c.Squad.ID)[2]
		a := r.join(t, salestest.Buyer(), link, "A")
		if _, err := r.env.Pool.Exec(context.Background(), "update sales.squad_seats set lock_until = now() - interval '1 second' where squad_id = $1 and seat_no = 2", c.Squad.ID); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var out checkout.Outcome
		var payErr, joinErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			out, payErr = r.env.Svc.Complete(context.Background(), r.sale.Org, a.OrderID, "late-"+a.OrderID[:8], "late", nil)
		}()
		go func() {
			defer wg.Done()
			_, joinErr = r.svc.Join(context.Background(), salestest.Buyer(), link, "c", "B")
		}()
		wg.Wait()
		if payErr != nil || isDeadlock(joinErr) {
			t.Fatalf("round %d: pay %v join %v", i, payErr, joinErr)
		}
		if out.Paid == (joinErr == nil) {
			t.Fatalf("round %d: paid %v and join %v", i, out.Paid, joinErr)
		}
		if !out.Paid && !out.Refund {
			t.Fatalf("round %d: the losing payment was neither paid nor refunded", i)
		}
	}
}
