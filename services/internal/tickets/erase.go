package tickets

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/botdefence"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/queue"
)

// Person is whose sales data an erasure removes: the account and its verified email (guest orders
// placed with that email are theirs too).
type Person struct {
	Sub   string
	Email string
}

// Erased counts what an erasure changed.
type Erased struct {
	Organisers   int `json:"organisers"`
	Orders       int `json:"orders"`
	Tickets      int `json:"tickets"`
	Wallets      int `json:"wallets"`
	SavedCards   int `json:"savedCards"`
	QueueEntries int `json:"queueEntries"`
}

// Erase deletes a person's personal data from the sales schema (GDPR; fan-account capability),
// keeping what the law requires for money in anonymised form: orders keep their lines, totals and
// states, payment attempts and the wallet ledger keep every amount, but no row names the person any
// more. Orders lose the buyer's id, name, email, answers and cap identity; their cap-ledger rows go;
// open instalment payments are cancelled; tickets the person holds are cancelled (the door feed
// revokes them and drops the name) and lose the holder; wallets lose their owner and stand code;
// saved cards are removed; waiting-room audit rows (a keyed hash of sale and subject) are deleted.
// Refused while the person has an order in progress (held, paying, or paid and still being
// issued). Only rows of the requesting account, or of its guest identities on its own orders, are
// touched (review D-b).
func (s *Service) Erase(ctx context.Context, p Person) (*Erased, error) {
	if p.Sub == "" || strings.HasPrefix(p.Sub, "erased:") {
		return nil, apperr.New(http.StatusUnprocessableEntity, "invalid_request", "Nothing to erase.", false)
	}
	email := strings.ToLower(strings.TrimSpace(p.Email))
	var orgs []string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select organiser_id::text from sales.person_organisers($1, $2)
			union select organiser_id::text from sales.person_resale_organisers($1)`, p.Sub, email)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var o string
			if err := rows.Scan(&o); err != nil {
				return err
			}
			orgs = append(orgs, o)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	// Nothing changes while an order is in progress anywhere.
	for _, org := range orgs {
		var live int
		if err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `select count(*) from sales.orders where (state in ('held', 'paying', 'payment_failed') or (state = 'paid' and not rehearsal))
				and (buyer_id = $1 or ($2 <> '' and buyer_kind = 'guest' and buyer_email = $2))`, p.Sub, email).Scan(&live)
		}); err != nil {
			return nil, err
		}
		if live > 0 {
			return nil, apperr.New(http.StatusConflict, CodeLiveOrder, "Finish or cancel your order in progress first.", true)
		}
	}
	out := &Erased{Organisers: len(orgs)}
	for _, org := range orgs {
		if err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
			return s.eraseIn(ctx, tx, org, p.Sub, email, out)
		}); err != nil {
			return nil, err
		}
	}
	// Waiting-room audit rows are stored under a keyed hash of sale and subject.
	if len(s.IdentitySecret) > 0 {
		type sale struct{ org, id string }
		var sales []sale
		if err := db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, "select organiser_id::text, sale_id::text from sales.recent_sales(5000)")
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var x sale
				if err := rows.Scan(&x.org, &x.id); err != nil {
					return err
				}
				sales = append(sales, x)
			}
			return rows.Err()
		}); err != nil {
			return nil, err
		}
		byOrg := map[string][]string{}
		for _, x := range sales {
			// The account's own places only (review D-b: a guest id may be someone else's too).
			byOrg[x.org] = append(byOrg[x.org], queue.IdentityHash(s.IdentitySecret, x.id, p.Sub))
		}
		for org, hashes := range byOrg {
			if err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
				tag, err := tx.Exec(ctx, "delete from sales.queue_entries where identity_hash = any($1)", hashes)
				out.QueueEntries += int(tag.RowsAffected())
				return err
			}); err != nil {
				return nil, err
			}
		}
	}
	if s.Log != nil {
		s.Log.Info("personal sales data erased", "organisers", out.Organisers, "orders", out.Orders, "tickets", out.Tickets, "wallets", out.Wallets, "savedCards", out.SavedCards, "queueEntries", out.QueueEntries)
	}
	return out, nil
}

func (s *Service) eraseIn(ctx context.Context, tx pgx.Tx, org, sub, email string, out *Erased) error {
	// The person's orders, locked (review D-b: an issue or a payment cannot run underneath): bought
	// with the account, or as a guest with their verified email.
	rows, err := tx.Query(ctx, `select id::text, buyer_id, buyer_kind, case when rehearsal and state = 'paid' then 'rehearsal' else state end from sales.orders
		where buyer_id = $1 or ($2 <> '' and buyer_kind = 'guest' and buyer_email = $2) order by id for update`, sub, email)
	if err != nil {
		return err
	}
	var orders, guests []string
	live := false
	for rows.Next() {
		var id, buyer, kind, state string
		if err := rows.Scan(&id, &buyer, &kind, &state); err != nil {
			rows.Close()
			return err
		}
		orders = append(orders, id)
		if kind == "guest" {
			guests = append(guests, buyer)
		}
		if state == "held" || state == "paying" || state == "payment_failed" || state == "paid" {
			live = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if live {
		return apperr.New(http.StatusConflict, CodeLiveOrder, "Finish or cancel your order in progress first.", true)
	}
	// Tickets the person holds: with the account, or with one of their guest identities on one of
	// their own orders (a guest id other people also bought with stays theirs). Locked in id order
	// before any feed write (review D-f), cancelled through the feed, then without holder.
	tks, err := lockTickets(ctx, tx, `holder_id = $1 or (holder_id = any($2) and order_id = any($3::uuid[]))`, sub, guests, orders)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(tks))
	for _, t := range tks {
		ids = append(ids, t.ID)
		if t.State != Cancelled {
			if _, err := ReissueTx(ctx, tx, t.ID, t.Generation, Change{Reason: "erased", Cancel: true, ClearName: true}); err != nil {
				return err
			}
		}
	}
	if len(ids) > 0 {
		tag, err := tx.Exec(ctx, `update sales.tickets set holder_kind = 'erased', holder_id = 'erased:' || id::text, prev_holder_id = null, holder_name = null, updated_at = now()
			where id = any($1::uuid[])`, ids)
		if err != nil {
			return err
		}
		out.Tickets += int(tag.RowsAffected())
		if err := scrubFeedNamesTx(ctx, tx, org, ids); err != nil {
			return err
		}
	}
	// Step 9: the person's listings (withdrawn while still listed; a sold one keeps its amounts and
	// payout entry), transfers (pending ones cancelled; transfers sent to their email lose the
	// recipient's hash and masked hint), waitlist places (ended, allocating ones too; the worker
	// voids each pre-authorisation: voided_at stays empty until it did) and lottery registrations
	// (anonymised, so the published draw order stays verifiable; the keyed email hash stays, so the
	// same email cannot register for that lottery again), each without the person's id. Locked
	// after the tickets.
	recipient := ""
	if email != "" && len(s.IdentitySecret) > 0 {
		recipient = TransferRecipientHash(s.IdentitySecret, org, email)
	}
	if _, err := tx.Exec(ctx, `update sales.ticket_transfers set recipient_hash = null, recipient_hint = null,
		state = case when state = 'pending' then 'cancelled' else state end, ended_at = case when state = 'pending' then now() else ended_at end
		where $1 <> '' and recipient_hash = $1`, recipient); err != nil {
		return err
	}
	for _, q := range []string{
		`update sales.resale_listings set state = case when state = 'listed' then 'withdrawn' else state end,
			end_reason = case when state = 'listed' then 'erased' else end_reason end, ended_at = coalesce(ended_at, now()), updated_at = now(),
			seller_id = 'erased:' || id::text where seller_id = $1`,
		`update sales.resale_listings set buyer_id = 'erased:' || id::text where buyer_id = $1`,
		`update sales.ticket_transfers set state = case when state = 'pending' then 'cancelled' else state end, ended_at = coalesce(ended_at, now()),
			sender_id = 'erased:' || id::text where sender_id = $1`,
		`update sales.ticket_transfers set accepted_by = 'erased:' || id::text where accepted_by = $1`,
		`update sales.waitlist_entries set state = case when state in ('waiting', 'allocating') then 'ended' else state end, reason = coalesce(reason, 'erased'),
			voided_at = case when state in ('waiting', 'allocating') then null else voided_at end,
			fan_id = 'erased:' || id::text, cap_identity = null, ended_at = coalesce(ended_at, now()), updated_at = now() where fan_id = $1`,
		`update sales.lottery_registrations set fan_id = 'erased:' || id::text, client_hash = null, code_hash = null where fan_id = $1`,
	} {
		if _, err := tx.Exec(ctx, q, sub); err != nil {
			return err
		}
	}
	// Someone else holds a ticket the person held before: only the person's trace goes.
	if _, err := tx.Exec(ctx, `update sales.tickets set prev_holder_id = null where prev_holder_id = $1`, sub); err != nil {
		return err
	}
	if len(orders) > 0 {
		// Saved cards of the person's guest identities that their own orders used.
		if len(guests) > 0 {
			tag, err := tx.Exec(ctx, `update sales.saved_payment_methods set owner_id = 'erased:' || id::text, label = 'Removed card', deleted_at = coalesce(deleted_at, now())
				where owner_id = any($1) and id in (select saved_method_id from sales.payment_attempts where order_id = any($2::uuid[]) and saved_method_id is not null
					union select saved_method_id from sales.instalment_plans where order_id = any($2::uuid[]) and saved_method_id is not null)`, guests, orders)
			if err != nil {
				return err
			}
			out.SavedCards += int(tag.RowsAffected())
		}
		if _, err := tx.Exec(ctx, `update sales.instalment_parts set state = 'cancelled' where state in ('scheduled', 'overdue')
			and plan_id in (select id from sales.instalment_plans where order_id = any($1::uuid[]) and state in ('pending', 'active'))`, orders); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update sales.instalment_plans set state = 'cancelled' where order_id = any($1::uuid[]) and state in ('pending', 'active')`, orders); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update sales.payment_attempts set buyer_id = 'erased:' || order_id::text where order_id = any($1::uuid[])`, orders); err != nil {
			return err
		}
		// The person's ledger rows; a covered squad ticket another person claimed keeps its rows,
		// which now count for the claimant (step 8 review sec L4).
		if _, err := tx.Exec(ctx, `delete from sales.cap_ledger c where c.order_id = any($1::uuid[])
			and not exists (select 1 from sales.squad_seats s where s.organiser_id = c.organiser_id and s.order_id = c.order_id and s.claimed_by is not null and s.claimed_by <> $2)`, orders, sub); err != nil {
			return err
		}
		// Step 10: the consents they gave go too (the audience never lists them again).
		if _, err := tx.Exec(ctx, "delete from sales.order_consents where order_id = any($1::uuid[])", orders); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `update sales.orders set buyer_id = 'erased:' || id::text, buyer_email = null, buyer_name = null, answers = '{}'::jsonb,
			cap_identity = null, updated_at = now() where id = any($1::uuid[])`, orders)
		if err != nil {
			return err
		}
		out.Orders += int(tag.RowsAffected())
	}
	// Squad buy (step 8): the names the person chose and their trace on squads and seats; the
	// squads themselves stay (other people's seats and tickets).
	if _, err := tx.Exec(ctx, `update sales.squads set leader_name = null, leader_id = 'erased:' || id::text where leader_id = $1 or leader_id = any($2)`, sub, guests); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update sales.squad_seats set display_name = null, payer_id = null where payer_id = $1 or payer_id = any($2)`, sub, guests); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update sales.squad_seats set claimed_by = 'erased:' || squad_id::text || ':' || seat_no where claimed_by = $1`, sub); err != nil {
		return err
	}
	// The person's ledger rows on other people's orders (a squad ticket they claimed), by identity.
	if len(s.IdentitySecret) > 0 {
		var ids []string
		for _, raw := range botdefence.Identities("account", sub, email) {
			ids = append(ids, botdefence.IdentityHash(s.IdentitySecret, org, raw))
		}
		if _, err := tx.Exec(ctx, `delete from sales.cap_ledger where identity_hash = any($1)`, ids); err != nil {
			return err
		}
	}
	// The account's own top-ups, saved cards and wallets.
	if _, err := tx.Exec(ctx, `update sales.payment_attempts set buyer_id = 'erased:' || id::text where purpose = 'topup' and buyer_id = $1`, sub); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `update sales.saved_payment_methods set owner_id = 'erased:' || id::text, label = 'Removed card', deleted_at = coalesce(deleted_at, now()) where owner_id = $1`, sub)
	if err != nil {
		return err
	}
	out.SavedCards += int(tag.RowsAffected())
	tag, err = tx.Exec(ctx, `update sales.wallet_accounts set owner = 'erased:' || id::text, code = null where owner = $1 and kind in ('fan_balance', 'fan_season_credit')`, sub)
	if err != nil {
		return err
	}
	out.Wallets += int(tag.RowsAffected())
	return nil
}

// scrubFeedNamesTx removes holder names that older feed rows still carry (review D-c) through the
// index role's narrow function: the feed stays append-only for the core otherwise.
func scrubFeedNamesTx(ctx context.Context, tx pgx.Tx, org string, ticketIDs []string) error {
	_, err := tx.Exec(ctx, "select sales.scrub_feed_names($1::uuid, $2::uuid[])", org, ticketIDs)
	return err
}

// TransferRecipientHash is the keyed hash a transfer keeps of its recipient's email (normalised:
// lower case, trimmed), per organiser: resale makes it, the erasure recomputes it.
func TransferRecipientHash(secret []byte, org, email string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("transfer-recipient|" + org + "|" + strings.ToLower(strings.TrimSpace(email))))
	return hex.EncodeToString(m.Sum(nil))
}
