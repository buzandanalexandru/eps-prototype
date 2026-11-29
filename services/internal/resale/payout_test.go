package resale_test

import (
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

// Scenario "Payout recorded": a ticket listed at 280 RON with a 15 RON fee is sold; the ledger
// shows 280 RON in from the buyer (the provider's clearing account), 265 RON to the seller's EPS
// Wallet and 15 RON to the fee account, and the entry sums to zero. The reconciliation over every
// sold listing balances.
func TestPayoutRecorded(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	seller, tk := r.Ticket(t)
	l := list(t, r, seller, tk, 28000)
	buyer := salestest.Buyer()
	o := r.Sale.Details(t, buy(t, r, buyer, l))
	press(t, r, buyer, o, "approve")
	waitState(t, r, o.ID, checkout.Issued)
	entry := r.Str(t, "select payout_entry_id::text from sales.resale_listings where id = $1", l.ID)
	lines := map[string]int64{}
	rows, err := r.Env.Pool.Query(bg, `select a.kind || ':' || a.owner, j.amount_minor from sales.journal_lines j join sales.wallet_accounts a on a.id = j.account_id
		where j.entry_id = $1`, entry)
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	for rows.Next() {
		var k string
		var v int64
		_ = rows.Scan(&k, &v)
		lines[k] = v
		sum += v
	}
	rows.Close()
	provider := r.Str(t, "select provider from sales.payment_attempts where order_id = $1 and state = 'succeeded'", o.ID)
	if sum != 0 || lines["psp_clearing:"+provider] != -28000 || lines["fan_balance:"+seller.ID] != 26500 || lines["resale_fees:"+r.Sale.Org] != 1500 || len(lines) != 3 {
		t.Fatalf("payout entry: %v (sum %d)", lines, sum)
	}
	if bal := r.Int(t, "select balance_minor from sales.wallet_accounts where kind = 'fan_balance' and owner = $1", seller.ID); bal != 26500 {
		t.Fatalf("seller's EPS Wallet: %d", bal)
	}
	// Reconciliation: every sold listing's price is the seller's credit plus the fee, in one
	// balanced entry.
	if n := r.Int(t, `select count(*) from sales.resale_listings l where l.state = 'sold' and (l.payout_entry_id is null
		or (select coalesce(sum(amount_minor), 0) from sales.journal_lines j where j.entry_id = l.payout_entry_id) <> 0
		or (select coalesce(sum(amount_minor), 0) from sales.journal_lines j where j.entry_id = l.payout_entry_id and j.amount_minor > 0) <> l.price_minor)`); n != 0 {
		t.Fatalf("%d sold listings do not reconcile", n)
	}
}

// Scenario "Reissue fails after payment": the ticket can no longer change hands when the payment
// is confirmed (here it was cancelled underneath); no payout is posted, the payment is refunded at
// the provider (simulated) and the ticket is not moved.
func TestReissueFailsAfterPayment(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	seller, tk := r.Ticket(t)
	l := list(t, r, seller, tk, 28000)
	buyer := salestest.Buyer()
	o := r.Sale.Details(t, buy(t, r, buyer, l))
	r.Exec(t, "update sales.tickets set generation = generation + 1 where id = $1", tk.ID)
	press(t, r, buyer, o, "approve")
	waitState(t, r, o.ID, checkout.Refunded)
	if n := r.Int(t, "select count(*) from sales.journal_entries where kind = 'resale_payout'"); n != 0 {
		t.Fatalf("payout posted: %d", n)
	}
	waitAttempt := func() string {
		return r.Str(t, "select state from sales.payment_attempts where order_id = $1 order by created_at desc limit 1", o.ID)
	}
	if st := waitAttempt(); st != "refunded" && st != "refund_pending" {
		t.Fatalf("payment not refunded: %s", st)
	}
	if got := r.Load(t, tk.ID); got.HolderID != seller.ID {
		t.Fatalf("ticket moved: %+v", got)
	}
	if s := r.Str(t, "select state from sales.resale_listings where id = $1", l.ID); s != "listed" {
		t.Fatalf("listing: %s", s)
	}
}
