package checkout

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// CodeNotPaidInFull is the refund reason of a resale or upgrade payment that did not cover the
// order in one payment.
const CodeNotPaidInFull = "EPS-NOT-PAID-IN-FULL"

// PaidInFullTx reports whether ref is a payment of the whole order in one go (step 9 review 1): a
// succeeded full-plan order attempt for this order of at least its total, or the capture of a
// waitlist pre-authorisation (wl:<entry>) that names this order and covers its total. Anything
// else (an instalment deposit, an unknown reference) is not.
func PaidInFullTx(ctx context.Context, tx pgx.Tx, o *Order, ref string) (bool, error) {
	if o.PayPlan != "" && o.PayPlan != "full" {
		return false, nil
	}
	if id, ok := strings.CutPrefix(ref, "wl:"); ok {
		if _, err := uuid.Parse(id); err != nil {
			return false, nil
		}
		var n int64
		err := tx.QueryRow(ctx, "select authorised_minor from sales.waitlist_entries where id = $1 and order_id = $2", id, o.ID).Scan(&n)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return err == nil && n >= o.TotalMinor, err
	}
	if _, err := uuid.Parse(ref); err != nil {
		return false, nil
	}
	var plan, purpose string
	var amount int64
	err := tx.QueryRow(ctx, "select plan, purpose, amount_minor from sales.payment_attempts where id = $1 and order_id = $2", ref, o.ID).Scan(&plan, &purpose, &amount)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return plan == "full" && purpose == "order" && amount >= o.TotalMinor, nil
}

// Special completes an order that changes an existing ticket instead of issuing new ones (step 9:
// resale and upgrade orders). Complete calls it inside the paid transaction, after the order's row
// lock: CheckTx first (it locks what it will change and says whether the order can still complete;
// when it cannot, the payment is refunded with the code it gives and nothing else changes), then,
// once the order is paid, ApplyTx (the reissue, the payout, the order moved to issued). Every lock
// a Special takes comes after the order's row (order, then ticket, then listing).
type Special interface {
	// ref is the payment's reference (the attempt id, or wl:<entry> for a waitlist capture):
	// CheckTx refuses a payment that is not the whole amount in one go (PaidInFullTx).
	CheckTx(ctx context.Context, tx pgx.Tx, o *Order, ref string) (ok bool, code string, err error)
	ApplyTx(ctx context.Context, tx pgx.Tx, o *Order, ref string) error
	// After runs once the paid transaction committed (an upgrade returns the original unit).
	After(ctx context.Context, o *Order)
}

// UnitReturner gives sold units back to sale once per id (inventory.Sharded.ReturnUnits).
type UnitReturner interface {
	ReturnUnits(ctx context.Context, org, event, id string, units map[string]int64) error
}

// AccessGate guards products a lottery holds (step 9, design D8): a hold of such a product needs a
// winner's access code for the buyer, covering the quantity. It returns a bind step that runs in
// the order's insert transaction and refuses a code another live order is using.
type AccessGate interface {
	BeforeHold(ctx context.Context, org, eventID string, b Buyer, qty map[string]int, code string) (func(ctx context.Context, tx pgx.Tx, orderID string) error, error)
}
