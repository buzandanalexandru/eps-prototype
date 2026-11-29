package squad_test

import (
	"context"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/squad"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

func (r *rig) attemptCount(t *testing.T, orderID string) int {
	t.Helper()
	var n int
	err := db.WithTx(context.Background(), r.env.Pool, db.RoleCore, r.sale.Org, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), "select count(*) from sales.payment_attempts where order_id = $1", orderID).Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Scenario "Friend pays in full": seat 2 paid on the provider, the ticket issued to the friend, and
// the squad shows 2 of 4 paid.
func TestFriendPaysInFull(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 4)
	friend := salestest.Guest()
	j := r.join(t, friend, r.links(t, leader, c.Squad.ID)[2], "Bo")
	o := r.details(t, j.OrderID)
	res, err := r.press(t, friend, o, "key-friend-0001", "")
	if err != nil {
		t.Fatal(err)
	}
	pagePost(t, res.ActionURL, "approve")
	r.waitState(t, j.OrderID, checkout.Paid)
	v := r.view(t, leader, c.Squad.ID)
	if v.Paid != 2 || seatStatus(v, 2) != squad.SeatPaid || v.State != squad.Active {
		t.Fatalf("paid %d seat 2 %s state %s", v.Paid, seatStatus(v, 2), v.State)
	}
	if n, err := r.tickets.Issue(context.Background(), r.sale.Org, j.OrderID); err != nil || n != 1 {
		t.Fatalf("issue %d %v", n, err)
	}
	var holder string
	_ = db.WithTx(context.Background(), r.env.Pool, db.RoleCore, r.sale.Org, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), "select holder_id from sales.tickets where order_id = $1", j.OrderID).Scan(&holder)
	})
	if holder != friend.ID {
		t.Fatalf("ticket held by %q, want the friend", holder)
	}
	// The leader's wallet does not hold the friend's ticket.
	trip, err := r.tickets.TripOf(context.Background(), tickets.Holder{ID: leader.ID, Kind: "account"})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range trip.Events {
		for _, it := range ev.Items {
			if it.OrderID == j.OrderID {
				t.Fatal("the friend's ticket is in the leader's wallet")
			}
		}
	}
	// The friend's own squad view (a member): states only, no names.
	mv := r.view(t, friend, c.Squad.ID)
	if mv.Role != squad.RoleMember || mv.Paid != 2 {
		t.Fatalf("member view %+v", mv)
	}
}

// Scenario "Friend chooses instalments": the first instalment pays the seat; the rest is scheduled.
func TestFriendChoosesInstalments(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 2)
	friend := salestest.Buyer()
	j := r.join(t, friend, r.links(t, leader, c.Squad.ID)[2], "Bo")
	o := r.details(t, j.OrderID)
	res, err := r.press(t, friend, o, "key-inst-0001", "instalments")
	if err != nil {
		t.Fatal(err)
	}
	pagePost(t, res.ActionURL, "approve")
	r.waitState(t, j.OrderID, checkout.Paid)
	var plan string
	var parts int
	_ = db.WithTx(context.Background(), r.env.Pool, db.RoleCore, r.sale.Org, func(tx pgx.Tx) error {
		if err := tx.QueryRow(context.Background(), "select state from sales.instalment_plans where order_id = $1", j.OrderID).Scan(&plan); err != nil {
			return err
		}
		return tx.QueryRow(context.Background(), `select count(*) from sales.instalment_parts p join sales.instalment_plans pl on pl.id = p.plan_id
			where pl.order_id = $1 and p.state = 'scheduled'`, j.OrderID).Scan(&parts)
	})
	if plan != "active" || parts < 1 {
		t.Fatalf("plan %q with %d scheduled parts", plan, parts)
	}
	if v := r.waitSquad(t, leader, c.Squad.ID, squad.Complete); v.State != squad.Complete {
		t.Fatalf("squad %s", v.State)
	}
}

// Scenario "Payment declined": the seat goes back to open and the friend can try again.
func TestPaymentDeclined(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 2)
	link := r.links(t, leader, c.Squad.ID)[2]
	friend := salestest.Buyer()
	j := r.join(t, friend, link, "Bo")
	o := r.details(t, j.OrderID)
	res, err := r.press(t, friend, o, "key-decl-0001", "")
	if err != nil {
		t.Fatal(err)
	}
	pagePost(t, res.ActionURL, "decline_funds")
	r.waitState(t, j.OrderID, checkout.PaymentFailed)
	lv, err := r.svc.LinkView(context.Background(), friend, link, "c")
	if err != nil {
		t.Fatal(err)
	}
	if lv.Seat.Status != squad.SeatOpen || !lv.Seat.Mine {
		t.Fatalf("after a decline %+v", lv.Seat)
	}
	res, err = r.press(t, friend, r.order(t, j.OrderID), "key-decl-0002", "")
	if err != nil {
		t.Fatal(err)
	}
	pagePost(t, res.ActionURL, "approve")
	r.waitState(t, j.OrderID, checkout.Paid)
	if v := r.view(t, leader, c.Squad.ID); v.Paid != 2 {
		t.Fatalf("paid %d", v.Paid)
	}
}

// Scenario "Friend over their own cap": refused before any charge; the seat stays open.
func TestFriendOverTheirCap(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 2)
	link := r.links(t, leader, c.Squad.ID)[2]
	friend := salestest.Buyer()
	// The snapshot's per-account maximum is 6: the friend already bought 6.
	own := r.sale.Hold(t, friend, checkout.Item{ProductID: salestest.ProductGA, Qty: 6})
	r.complete(t, own.ID)
	_, err := r.svc.Join(context.Background(), friend, link, "c", "Bo")
	if code(err) != apperr.CapReached {
		t.Fatalf("want %s, got %v", apperr.CapReached, err)
	}
	lv, _ := r.svc.LinkView(context.Background(), salestest.Buyer(), link, "c")
	if lv.Seat.Status != squad.SeatOpen {
		t.Fatalf("seat %s", lv.Seat.Status)
	}
}

// Scenario "Two friends open the same link and pay at once": one proceeds, the other is told someone
// is paying and is never charged.
func TestTwoPayersAtOnce(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 3)
	link := r.links(t, leader, c.Squad.ID)[3]
	a, b := salestest.Buyer(), salestest.Buyer()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	joined := make([]*squad.Joined, 2)
	for i, who := range []checkout.Buyer{a, b} {
		wg.Add(1)
		go func(i int, who checkout.Buyer) {
			defer wg.Done()
			joined[i], errs[i] = r.svc.Join(context.Background(), who, link, "c", "F")
		}(i, who)
	}
	wg.Wait()
	ok, taken := 0, 0
	winner := -1
	for i, err := range errs {
		switch code(err) {
		case "":
			ok++
			winner = i
		case apperr.SquadSeatTaken:
			taken++
		default:
			t.Fatalf("join %d: %v", i, err)
		}
	}
	if ok != 1 || taken != 1 {
		t.Fatalf("%d joined, %d refused", ok, taken)
	}
	who := []checkout.Buyer{a, b}[winner]
	o := r.details(t, joined[winner].OrderID)
	res, err := r.press(t, who, o, "key-race-0001", "")
	if err != nil {
		t.Fatal(err)
	}
	pagePost(t, res.ActionURL, "approve")
	r.waitState(t, o.ID, checkout.Paid)
	// The loser has no order and no attempt anywhere.
	if id, _ := r.env.Svc.LiveOrderOf(context.Background(), r.sale.Org, r.sale.Event, []checkout.Buyer{a, b}[1-winner].ID); id != "" {
		t.Fatal("the refused friend holds an order")
	}
	var n int
	_ = db.WithTx(context.Background(), r.env.Pool, db.RoleCore, r.sale.Org, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), "select count(*) from sales.payment_attempts where buyer_id = $1", []checkout.Buyer{a, b}[1-winner].ID).Scan(&n)
	})
	if n != 0 {
		t.Fatalf("the refused friend has %d payment attempts", n)
	}
}

// A friend whose join lapsed loses the seat to the next friend, and their own late Pay press is
// refused before any charge (the seat's order is no longer theirs).
func TestPressAfterTheSeatMovedOn(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 2)
	link := r.links(t, leader, c.Squad.ID)[2]
	a := salestest.Buyer()
	ja := r.join(t, a, link, "A")
	oa := r.details(t, ja.OrderID)
	if _, err := r.env.Pool.Exec(context.Background(), "update sales.squad_seats set lock_until = now() - interval '1 second' where squad_id = $1 and seat_no = 2", c.Squad.ID); err != nil {
		t.Fatal(err)
	}
	b := salestest.Buyer()
	r.join(t, b, link, "B")
	if _, err := r.press(t, a, oa, "key-late-0001", ""); code(err) != apperr.OrderState {
		t.Fatalf("a's press after the seat moved on: %v", err)
	}
	if n := r.attemptCount(t, oa.ID); n != 0 {
		t.Fatalf("%d attempts for a's old order", n)
	}
}

// Scenario "Double click and retry": exactly one charge for the seat.
func TestDoubleClickOneCharge(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 2)
	friend := salestest.Buyer()
	j := r.join(t, friend, r.links(t, leader, c.Squad.ID)[2], "Bo")
	o := r.details(t, j.OrderID)
	first, err := r.press(t, friend, o, "key-dbl-0001", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.press(t, friend, o, "key-dbl-0001", "")
	if err != nil {
		t.Fatal(err)
	}
	third, err := r.press(t, friend, r.order(t, o.ID), "key-dbl-0002", "") // a retry with a new key while the first is open
	if err != nil {
		t.Fatal(err)
	}
	if first.Attempt.ID != second.Attempt.ID || first.Attempt.ID != third.Attempt.ID {
		t.Fatal("a second attempt")
	}
	pagePost(t, first.ActionURL, "approve")
	r.waitState(t, o.ID, checkout.Paid)
	if n := r.attemptCount(t, o.ID); n != 1 {
		t.Fatalf("%d attempts", n)
	}
}

// Scenario "Price steps up during the squad": one snapshot whose ladder steps up after 3 sold; the
// squad was held at the first step, friends pay it after the step, a new solo order pays the next.
func TestPriceLockedAtHoldTime(t *testing.T) {
	r := newRig(t, 100)
	r.sale.Publish(t, func(doc map[string]any) {
		doc["rules"].(map[string]any)["squad"] = map[string]any{"enabled": true, "windowMinutes": 30}
		for _, p := range doc["products"].([]any) {
			pm := p.(map[string]any)
			if pm["productId"] == salestest.ProductGA {
				three := 3
				pm["priceSteps"] = []any{
					map[string]any{"index": 0, "mode": "by_sales", "fromAt": nil, "afterSold": nil, "faceMinor": 30000, "allInMinor": 30750, "fanFeeMinor": 750, "organiserNetMinor": 30000},
					map[string]any{"index": 1, "mode": "by_sales", "fromAt": nil, "afterSold": three, "faceMinor": 35000, "allInMinor": 35875, "fanFeeMinor": 875, "organiserNetMinor": 35000},
				}
			}
		}
	})
	leader, c := r.active(t, 2)
	if c.Squad.UnitAllInMinor != 30750 {
		t.Fatalf("held at %d", c.Squad.UnitAllInMinor)
	}
	// Three more sold: the ladder is at 350 RON now.
	solo := r.sale.Hold(t, salestest.Buyer(), checkout.Item{ProductID: salestest.ProductGA, Qty: 3})
	r.complete(t, solo.ID)
	j := r.join(t, salestest.Buyer(), r.links(t, leader, c.Squad.ID)[2], "Bo")
	o := r.order(t, j.OrderID)
	if o.TotalMinor != 30750 || o.Lines[0].UnitFaceMinor != 30000 {
		t.Fatalf("friend pays %d (face %d), squad held at 30750", o.TotalMinor, o.Lines[0].UnitFaceMinor)
	}
	next := r.sale.Hold(t, salestest.Buyer(), checkout.Item{ProductID: salestest.ProductGA, Qty: 1})
	if next.Lines[0].UnitFaceMinor != 35000 {
		t.Fatalf("solo face %d after the step", next.Lines[0].UnitFaceMinor)
	}
}
