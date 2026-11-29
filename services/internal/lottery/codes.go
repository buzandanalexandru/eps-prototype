package lottery

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
)

// BeforeHold is the checkout's access gate (checkout.AccessGate, design D8): a product an open or
// drawn lottery holds is sold only with a winner's code, bound to the buyer's account, within its
// purchase window, for at most the quantity won, and not already spent. The returned step binds the
// code to the new order inside its insert transaction; it refuses a code another live order uses.
// A code is spent once its order is paid; an order that ends unpaid frees it until the window ends.
func (s *Service) BeforeHold(ctx context.Context, org, eventID string, b checkout.Buyer, qty map[string]int, code string) (func(ctx context.Context, tx pgx.Tx, orderID string) error, error) {
	products := make([]string, 0, len(qty))
	for p := range qty {
		products = append(products, p)
	}
	var lotteryID, product string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select id::text, product_id::text from sales.lottery_moments where event_id = $1 and product_id::text = any($2) and state <> 'ended'
			order by created_at limit 1`, eventID, products).Scan(&lotteryID, &product)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil // no lottery holds these products
	}
	if err != nil {
		return nil, err
	}
	if code == "" {
		return nil, problem(http.StatusForbidden, CodeCodeRequired, "This ticket is sold by lottery: winners buy it with their access code.").With("lotteryId", lotteryID)
	}
	if b.Kind != "account" {
		return nil, problem(http.StatusForbidden, CodeCodeInvalid, "Sign in with the account that won to use this code.")
	}
	var regID string
	var won int
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var spent bool
		err := tx.QueryRow(ctx, `select r.id::text, r.qty, coalesce(o.state in ('paid', 'issued'), false) from sales.lottery_registrations r
			left join sales.orders o on o.id = r.code_order_id
			where r.lottery_id = $1 and r.code_hash = $2 and r.won and r.fan_id = $3 and r.code_expires_at > now()`, lotteryID, codeHash(code), b.ID).Scan(&regID, &won, &spent)
		if errors.Is(err, pgx.ErrNoRows) {
			return problem(http.StatusForbidden, CodeCodeInvalid, "This access code is not valid for your account, or its purchase window has ended.")
		}
		if err != nil {
			return err
		}
		if spent {
			return problem(http.StatusConflict, CodeCodeInvalid, "This access code has already been used.")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for p, q := range qty {
		if p != product {
			continue
		}
		if q > won {
			return nil, problem(http.StatusUnprocessableEntity, CodeCodeInvalid, "Your code is for fewer tickets.").With("max", won)
		}
	}
	return func(ctx context.Context, tx pgx.Tx, orderID string) error {
		tag, err := tx.Exec(ctx, `update sales.lottery_registrations r set code_order_id = $2 where r.id = $1
			and (r.code_order_id is null or not exists (select 1 from sales.orders o where o.id = r.code_order_id and o.state in ('held', 'paying', 'payment_failed', 'paid', 'issued')))`, regID, orderID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return problem(http.StatusConflict, CodeCodeInUse, "This access code is being used for another order.")
		}
		redeemedC.Inc()
		return nil
	}, nil
}
