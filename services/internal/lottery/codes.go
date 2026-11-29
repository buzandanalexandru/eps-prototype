package lottery

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
)

// CheckTx is the checkout's access gate (checkout.AccessGate, design D8), inside the order's insert
// transaction: every line of a product an open or drawn lottery holds on that day (one lottery for
// the whole product holds every day) needs a winner's code. The code is looked up by its hash, then
// it must be the buyer's, within its purchase window, not spent, from the lottery holding each such
// line, and cover their quantity together (review 9). It is then bound to the new order, refused
// when another live order uses it. A code is spent once its order is paid; an order that ends
// unpaid frees it until the window ends. One indexed query when no lottery holds the cart.
func (s *Service) CheckTx(ctx context.Context, tx pgx.Tx, eventID string, b checkout.Buyer, lines []checkout.Line, code, orderID string) error {
	products := make([]string, 0, len(lines))
	for _, l := range lines {
		products = append(products, l.ProductID)
	}
	type held struct {
		id, product string
		instance    *string
	}
	var hs []held
	rows, err := tx.Query(ctx, `select id::text, product_id::text, instance_id from sales.lottery_moments
		where event_id = $1 and state <> 'ended' and product_id = any($2::uuid[])`, eventID, products)
	if err != nil {
		return err
	}
	for rows.Next() {
		var h held
		if err := rows.Scan(&h.id, &h.product, &h.instance); err != nil {
			rows.Close()
			return err
		}
		hs = append(hs, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(hs) == 0 {
		return nil
	}
	// The lottery holding each line ("" when none).
	lotteryOf := make([]string, len(lines))
	first := ""
	for i, l := range lines {
		for _, h := range hs {
			if h.product == l.ProductID && (h.instance == nil || (l.Instance != nil && *l.Instance == *h.instance)) {
				lotteryOf[i] = h.id
				if first == "" {
					first = h.id
				}
			}
		}
	}
	if first == "" {
		return nil
	}
	if code == "" {
		return problem(http.StatusForbidden, CodeCodeRequired, "This ticket is sold by lottery: winners buy it with their access code.").With("lotteryId", first)
	}
	if b.Kind != "account" {
		return problem(http.StatusForbidden, CodeCodeInvalid, "Sign in with the account that won to use this code.")
	}
	var regID, lotteryID string
	var won int
	var spent bool
	err = tx.QueryRow(ctx, `select r.id::text, r.lottery_id::text, coalesce(r.won_qty, 0), coalesce(o.state in ('paid', 'issued'), false) from sales.lottery_registrations r
		left join sales.orders o on o.id = r.code_order_id
		where r.code_hash = $1 and r.won and r.fan_id = $2 and r.code_expires_at > now()`, codeHash(code), b.ID).Scan(&regID, &lotteryID, &won, &spent)
	if errors.Is(err, pgx.ErrNoRows) {
		return problem(http.StatusForbidden, CodeCodeInvalid, "This access code is not valid for your account, or its purchase window has ended.")
	}
	if err != nil {
		return err
	}
	if spent {
		return problem(http.StatusConflict, CodeCodeInvalid, "This access code has already been used.")
	}
	n := 0
	for i, l := range lines {
		if lotteryOf[i] == "" {
			continue
		}
		if lotteryOf[i] != lotteryID {
			return problem(http.StatusForbidden, CodeCodeInvalid, "This access code is for another lottery's tickets.").With("lotteryId", lotteryOf[i])
		}
		n += l.Qty
	}
	if n > won {
		return problem(http.StatusUnprocessableEntity, CodeCodeInvalid, "Your code is for fewer tickets.").With("max", won)
	}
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
}
