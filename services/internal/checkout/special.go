package checkout

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Special completes an order that changes an existing ticket instead of issuing new ones (step 9:
// resale and upgrade orders). Complete calls it inside the paid transaction, after the order's row
// lock: CheckTx first (it locks what it will change and says whether the order can still complete;
// when it cannot, the payment is refunded with the code it gives and nothing else changes), then,
// once the order is paid, ApplyTx (the reissue, the payout, the order moved to issued). Every lock
// a Special takes comes after the order's row (order, then ticket, then listing).
type Special interface {
	CheckTx(ctx context.Context, tx pgx.Tx, o *Order) (ok bool, code string, err error)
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
