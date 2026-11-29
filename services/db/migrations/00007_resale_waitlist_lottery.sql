-- Resale, transfers, waitlists, lotteries and upgrades (step 9; F6, E9, E10, C7). Additive only:
-- three nullable or defaulted columns on sales.orders, one on sales.tickets, two widened CHECK
-- constraints (added NOT VALID, so nothing is scanned), five new tables and SECURITY DEFINER
-- functions. Every new table is organiser data: organiser_id NOT NULL, row-level security enabled
-- and forced, one organiser policy, composite foreign keys (organiser_id, id).
--
-- The existing tables this migration needs a lock on are locked first, in one statement in a fixed
-- order, with a short lock timeout (steps 7 and 8); cmd/migrate retries the whole migration on a
-- lock timeout or a deadlock (SQLSTATE 55P03 / 40P01).

-- +goose Up
SET LOCAL lock_timeout = '5s';
LOCK TABLE sales.orders, sales.tickets, sales.wallet_accounts, sales.journal_entries IN ACCESS EXCLUSIVE MODE;

-- What an order buys (design D3, D9): new tickets (sale), an existing ticket from its holder
-- (resale) or a better product for a ticket (upgrade). Resale and upgrade orders name the ticket.
ALTER TABLE sales.orders ADD COLUMN kind text NOT NULL DEFAULT 'sale',
    ADD COLUMN ticket_id uuid,
    ADD COLUMN listing_id uuid;
ALTER TABLE sales.orders ADD CONSTRAINT orders_kind_check CHECK (kind IN ('sale', 'resale', 'upgrade')) NOT VALID;
ALTER TABLE sales.orders ADD CONSTRAINT orders_kind_ticket_check CHECK ((kind = 'sale') = (ticket_id IS NULL)) NOT VALID;
ALTER TABLE sales.orders ADD CONSTRAINT orders_kind_listing_check CHECK ((kind = 'resale') = (listing_id IS NOT NULL)) NOT VALID;
-- Their indexes and composite foreign keys come in 00008 (built concurrently, validated without
-- blocking writes).

-- The ticket's face value (design D1) once it differs from its order line's all-in unit price: an
-- upgrade adds the difference. Null means the order line's price (every ticket issued so far).
ALTER TABLE sales.tickets ADD COLUMN face_minor bigint;
ALTER TABLE sales.tickets ADD CONSTRAINT tickets_face_check CHECK (face_minor IS NULL OR face_minor >= 0) NOT VALID;

-- Rollback safety (review 16): tickets are made only for sale orders. An older build (before step 9)
-- would issue tickets for a resale or upgrade order on order.paid; this refuses it in the database.
-- +goose StatementBegin
CREATE FUNCTION sales.tickets_only_for_sales() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $fn$
BEGIN
    IF EXISTS (SELECT 1 FROM sales.orders o WHERE o.organiser_id = NEW.organiser_id AND o.id = NEW.order_id AND o.kind <> 'sale') THEN
        RAISE EXCEPTION 'tickets are issued only for sale orders (order %)', NEW.order_id USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$fn$;
-- +goose StatementEnd
CREATE TRIGGER tickets_only_for_sales BEFORE INSERT ON sales.tickets FOR EACH ROW EXECUTE FUNCTION sales.tickets_only_for_sales();

-- The resale fee account (the organiser's published resale fee) and the payout entry kind.
ALTER TABLE sales.wallet_accounts DROP CONSTRAINT wallet_accounts_kind_check;
ALTER TABLE sales.wallet_accounts ADD CONSTRAINT wallet_accounts_kind_check
    CHECK (kind IN ('fan_balance', 'fan_season_credit', 'psp_clearing', 'organiser_sales', 'stand_sales', 'credit_breakage', 'resale_fees')) NOT VALID;
ALTER TABLE sales.journal_entries DROP CONSTRAINT journal_entries_kind_check;
ALTER TABLE sales.journal_entries ADD CONSTRAINT journal_entries_kind_check
    CHECK (kind IN ('topup', 'order_payment', 'stand_payment', 'season_close', 'credit_expiry', 'reversal', 'resale_payout')) NOT VALID;

-- A ticket offered for resale (design D3). One listed listing per ticket; the buyer's hold is the
-- live order that names the listing (orders.listing_id), so a hold ends with its order and needs no
-- sweep of its own.
CREATE TABLE sales.resale_listings (
    id               uuid        NOT NULL,
    organiser_id     uuid        NOT NULL,
    event_id         uuid        NOT NULL,
    ticket_id        uuid        NOT NULL,
    -- The ticket's generation when listed: a sale reissues exactly this one.
    generation       int         NOT NULL CHECK (generation BETWEEN 1 AND 65535),
    product_id       uuid        NOT NULL,
    instance_id      text        CHECK (instance_id IS NULL OR length(instance_id) <= 200),
    seller_id        text        NOT NULL CHECK (length(seller_id) BETWEEN 1 AND 200),
    price_minor      bigint      NOT NULL CHECK (price_minor >= 1),
    fee_minor        bigint      NOT NULL CHECK (fee_minor >= 0),
    face_minor       bigint      NOT NULL CHECK (face_minor >= 1),
    currency         text        NOT NULL CHECK (currency IN ('RON', 'EUR')),
    state            text        NOT NULL CHECK (state IN ('listed', 'sold', 'withdrawn', 'closed')),
    -- The waitlist has first call on it (design D6): hidden from the shop until the allocator
    -- either gave it to a waiting fan or found nobody who can take it.
    waitlist_pending boolean     NOT NULL DEFAULT false,
    -- The latest buyer order (live while a buyer holds it), and the paid one once sold.
    order_id         uuid,
    sold_order_id    uuid,
    buyer_id         text        CHECK (buyer_id IS NULL OR length(buyer_id) <= 200),
    payout_entry_id  uuid,
    end_reason       text        CHECK (end_reason IS NULL OR length(end_reason) <= 40),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    ended_at         timestamptz,
    CHECK (price_minor <= face_minor),
    CHECK (fee_minor < price_minor),
    PRIMARY KEY (organiser_id, id),
    UNIQUE (id),
    FOREIGN KEY (organiser_id, ticket_id) REFERENCES sales.tickets (organiser_id, id),
    FOREIGN KEY (organiser_id, order_id) REFERENCES sales.orders (organiser_id, id),
    FOREIGN KEY (organiser_id, sold_order_id) REFERENCES sales.orders (organiser_id, id),
    FOREIGN KEY (organiser_id, payout_entry_id) REFERENCES sales.journal_entries (organiser_id, id)
);
CREATE UNIQUE INDEX resale_listings_one_listed ON sales.resale_listings (organiser_id, ticket_id) WHERE state = 'listed';
CREATE INDEX resale_listings_shop_idx ON sales.resale_listings (organiser_id, event_id, product_id, price_minor) WHERE state = 'listed';
CREATE INDEX resale_listings_pending_idx ON sales.resale_listings (updated_at) WHERE state = 'listed' AND waitlist_pending;
CREATE INDEX resale_listings_seller_idx ON sales.resale_listings (organiser_id, seller_id);
CREATE INDEX resale_listings_event_idx ON sales.resale_listings (event_id) WHERE state = 'listed';

-- A free transfer to a friend (design D4): a 128-bit link token, stored only as its SHA-256.
CREATE TABLE sales.ticket_transfers (
    id               uuid        NOT NULL,
    organiser_id     uuid        NOT NULL,
    event_id         uuid        NOT NULL,
    ticket_id        uuid        NOT NULL,
    generation       int         NOT NULL CHECK (generation BETWEEN 1 AND 65535),
    sender_id        text        NOT NULL CHECK (length(sender_id) BETWEEN 1 AND 200),
    token_hash       bytea       NOT NULL CHECK (length(token_hash) = 32),
    -- A transfer by email: a keyed hash of the normalised address (only that verified email can
    -- accept) and a masked hint for the sender; the address itself is never stored.
    recipient_hash   text        CHECK (recipient_hash IS NULL OR length(recipient_hash) <= 100),
    recipient_hint   text        CHECK (recipient_hint IS NULL OR length(recipient_hint) <= 80),
    state            text        NOT NULL CHECK (state IN ('pending', 'accepted', 'cancelled', 'expired')),
    expires_at       timestamptz NOT NULL,
    accepted_by      text        CHECK (accepted_by IS NULL OR length(accepted_by) <= 200),
    created_at       timestamptz NOT NULL DEFAULT now(),
    ended_at         timestamptz,
    PRIMARY KEY (organiser_id, id),
    UNIQUE (id),
    UNIQUE (token_hash),
    FOREIGN KEY (organiser_id, ticket_id) REFERENCES sales.tickets (organiser_id, id)
);
CREATE UNIQUE INDEX ticket_transfers_one_pending ON sales.ticket_transfers (organiser_id, ticket_id) WHERE state = 'pending';
CREATE INDEX ticket_transfers_sender_idx ON sales.ticket_transfers (organiser_id, sender_id);

-- A fan waiting for a sold-out product with a simulated pre-authorisation (design D6).
CREATE TABLE sales.waitlist_entries (
    id               uuid        NOT NULL,
    organiser_id     uuid        NOT NULL,
    event_id         uuid        NOT NULL,
    product_id       uuid        NOT NULL,
    instance_id      text        CHECK (instance_id IS NULL OR length(instance_id) <= 200),
    fan_id           text        NOT NULL CHECK (length(fan_id) BETWEEN 1 AND 200),
    -- The fan's cap identity hashes (checked again at allocation).
    cap_identity     text        CHECK (cap_identity IS NULL OR length(cap_identity) <= 400),
    provider         text        NOT NULL CHECK (provider IN ('a', 'b')),
    auth_id          text        NOT NULL CHECK (length(auth_id) BETWEEN 1 AND 100),
    authorised_minor bigint      NOT NULL CHECK (authorised_minor >= 1),
    currency         text        NOT NULL CHECK (currency IN ('RON', 'EUR')),
    -- The window the fan agreed to: nothing is captured after it (the authorisation ends there).
    window_ends_at   timestamptz NOT NULL,
    flagged          boolean     NOT NULL DEFAULT false,
    state            text        NOT NULL CHECK (state IN ('waiting', 'allocating', 'allocated', 'left', 'expired', 'failed', 'ended')),
    listing_id       uuid,
    order_id         uuid,
    allocating_at    timestamptz,
    -- Passed over for now (another live order of the fan): not offered a listing before this.
    skip_until       timestamptz,
    -- When the pre-authorisation was voided at the provider (an ended place is voided once).
    voided_at        timestamptz,
    captured_minor   bigint,
    reason           text        CHECK (reason IS NULL OR length(reason) <= 40),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    ended_at         timestamptz,
    PRIMARY KEY (organiser_id, id),
    UNIQUE (id),
    FOREIGN KEY (organiser_id, listing_id) REFERENCES sales.resale_listings (organiser_id, id),
    FOREIGN KEY (organiser_id, order_id) REFERENCES sales.orders (organiser_id, id)
);
CREATE UNIQUE INDEX waitlist_one_per_fan ON sales.waitlist_entries (organiser_id, event_id, product_id, coalesce(instance_id, ''), fan_id)
    WHERE state IN ('waiting', 'allocating');
CREATE INDEX waitlist_head_idx ON sales.waitlist_entries (organiser_id, event_id, product_id, flagged, created_at) WHERE state = 'waiting';
CREATE INDEX waitlist_open_idx ON sales.waitlist_entries (window_ends_at) WHERE state IN ('waiting', 'allocating');
CREATE INDEX waitlist_unvoided_idx ON sales.waitlist_entries (updated_at) WHERE voided_at IS NULL AND state IN ('left', 'expired', 'failed', 'ended');
CREATE INDEX waitlist_listing_idx ON sales.waitlist_entries (organiser_id, listing_id) WHERE state = 'allocating';
CREATE INDEX waitlist_order_idx ON sales.waitlist_entries (organiser_id, order_id) WHERE order_id IS NOT NULL;
CREATE INDEX waitlist_fan_idx ON sales.waitlist_entries (organiser_id, fan_id);

-- A lottery sale moment (design D7): the seed's SHA-256 is published from creation; the seed
-- itself only after the draw.
CREATE TABLE sales.lottery_moments (
    id               uuid        NOT NULL,
    organiser_id     uuid        NOT NULL,
    event_id         uuid        NOT NULL,
    product_id       uuid        NOT NULL,
    instance_id      text        CHECK (instance_id IS NULL OR length(instance_id) <= 200),
    name             text        NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    opens_at         timestamptz NOT NULL,
    closes_at        timestamptz NOT NULL,
    tickets          int         NOT NULL CHECK (tickets BETWEEN 1 AND 1000000),
    max_per_person   int         NOT NULL CHECK (max_per_person BETWEEN 1 AND 10),
    purchase_hours   int         NOT NULL DEFAULT 48 CHECK (purchase_hours BETWEEN 1 AND 336),
    seed             bytea       NOT NULL CHECK (length(seed) = 32),
    commitment       text        NOT NULL CHECK (commitment ~ '^[0-9a-f]{64}$'),
    state            text        NOT NULL CHECK (state IN ('open', 'drawn', 'ended')),
    drawn_at         timestamptz,
    -- How far down the published order codes have been given (Draw next continues from here).
    next_position    int         NOT NULL DEFAULT 0 CHECK (next_position >= 0),
    -- Registrations so far (kept with each one, so a page never counts them).
    registrations    int         NOT NULL DEFAULT 0 CHECK (registrations >= 0),
    -- Sealed after the window closed and before the draw: SHA-256 of the canonical registration
    -- list (entry, quantity, flag), published so the list cannot change once the seed is known.
    registrations_hash text      CHECK (registrations_hash IS NULL OR registrations_hash ~ '^[0-9a-f]{64}$'),
    sealed_at        timestamptz,
    created_by       text        NOT NULL CHECK (length(created_by) BETWEEN 1 AND 200),
    created_at       timestamptz NOT NULL DEFAULT now(),
    ended_at         timestamptz,
    CHECK (closes_at > opens_at),
    PRIMARY KEY (organiser_id, id),
    UNIQUE (id)
);
CREATE INDEX lottery_moments_product_idx ON sales.lottery_moments (organiser_id, event_id, product_id) WHERE state <> 'ended';
-- One live lottery per product and day (review 9).
CREATE UNIQUE INDEX lottery_moments_one_live ON sales.lottery_moments (organiser_id, event_id, product_id, coalesce(instance_id, '')) WHERE state <> 'ended';
CREATE INDEX lottery_moments_seal_idx ON sales.lottery_moments (closes_at) WHERE state = 'open' AND sealed_at IS NULL;

CREATE TABLE sales.lottery_registrations (
    id               uuid        NOT NULL,
    organiser_id     uuid        NOT NULL,
    lottery_id       uuid        NOT NULL,
    fan_id           text        NOT NULL CHECK (length(fan_id) BETWEEN 1 AND 200),
    -- The public entry: SHA-256 of the lottery and the fan's account id, which the server cannot
    -- choose per lottery; the draw ranks this, and the published order lists it.
    entry_ref        text        NOT NULL CHECK (entry_ref ~ '^[0-9a-f]{64}$'),
    -- Keyed hashes: the verified email (one registration per person) and the client address (a
    -- bot signal); never the address or the email itself.
    email_hash       text        NOT NULL CHECK (length(email_hash) BETWEEN 1 AND 100),
    client_hash      text        CHECK (client_hash IS NULL OR length(client_hash) <= 100),
    qty              int         NOT NULL CHECK (qty BETWEEN 1 AND 10),
    flagged          boolean     NOT NULL DEFAULT false,
    -- Set by the draw: HMAC-SHA256(seed, id) in hex and the 1-based place in the published order.
    rank_hex         text        CHECK (rank_hex IS NULL OR rank_hex ~ '^[0-9a-f]{64}$'),
    position         int         CHECK (position IS NULL OR position >= 1),
    won              boolean,
    -- What a winner got (the tickets left may be fewer than they asked for); qty stays what they
    -- registered for, as the sealed list has it.
    won_qty          int         CHECK (won_qty IS NULL OR won_qty BETWEEN 1 AND 10),
    -- The winner's single-use access code (only its SHA-256), its purchase window and the order
    -- currently using it (the code is spent once that order is paid).
    code_hash        bytea       CHECK (code_hash IS NULL OR length(code_hash) = 32),
    code_expires_at  timestamptz,
    code_order_id    uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organiser_id, id),
    UNIQUE (id),
    FOREIGN KEY (organiser_id, lottery_id) REFERENCES sales.lottery_moments (organiser_id, id),
    FOREIGN KEY (organiser_id, code_order_id) REFERENCES sales.orders (organiser_id, id)
);
CREATE UNIQUE INDEX lottery_entry_idx ON sales.lottery_registrations (organiser_id, lottery_id, entry_ref);
CREATE INDEX lottery_client_idx ON sales.lottery_registrations (organiser_id, lottery_id, client_hash) WHERE client_hash IS NOT NULL;
CREATE UNIQUE INDEX lottery_one_per_account ON sales.lottery_registrations (organiser_id, lottery_id, fan_id);
CREATE UNIQUE INDEX lottery_one_per_email ON sales.lottery_registrations (organiser_id, lottery_id, email_hash);
CREATE UNIQUE INDEX lottery_codes_idx ON sales.lottery_registrations (code_hash) WHERE code_hash IS NOT NULL;
CREATE INDEX lottery_registrations_fan_idx ON sales.lottery_registrations (organiser_id, fan_id);

-- An upgrade's original unit to give back to sale (review 28), written in the paid transaction;
-- returned_at once the inventory took it back (the worker retries what a crash left).
CREATE TABLE sales.upgrade_returns (
    organiser_id     uuid        NOT NULL,
    order_id         uuid        NOT NULL,
    event_id         uuid        NOT NULL,
    draws            jsonb       NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    returned_at      timestamptz,
    PRIMARY KEY (organiser_id, order_id),
    UNIQUE (order_id),
    FOREIGN KEY (organiser_id, order_id) REFERENCES sales.orders (organiser_id, id)
);
CREATE INDEX upgrade_returns_due_idx ON sales.upgrade_returns (created_at) WHERE returned_at IS NULL;

-- +goose StatementBegin
DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['resale_listings', 'ticket_transfers', 'waitlist_entries', 'lottery_moments', 'lottery_registrations', 'upgrade_returns']
    LOOP
        EXECUTE format('ALTER TABLE sales.%I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE sales.%I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY organiser_isolation ON sales.%I
            USING (organiser_id = nullif(current_setting('app.organiser_id', true), '')::uuid)
            WITH CHECK (organiser_id = nullif(current_setting('app.organiser_id', true), '')::uuid)$p$, t);
        EXECUTE format('GRANT SELECT, INSERT, UPDATE ON sales.%I TO eps_core', t);
        EXECUTE format('REVOKE ALL ON sales.%I FROM eps_web', t);
    END LOOP;
END
$$;
-- +goose StatementEnd

-- The index role reads ids, organisers, states and the lookup columns only (spec-map rule); the
-- worker's hand-outs lock the rows they return (FOR UPDATE SKIP LOCKED needs an UPDATE grant and
-- policy).
GRANT SELECT (id, organiser_id, event_id, state, waitlist_pending, updated_at, seller_id, buyer_id), UPDATE (updated_at) ON sales.resale_listings TO eps_sales_index;
CREATE POLICY sales_index ON sales.resale_listings FOR SELECT TO eps_sales_index USING (true);
CREATE POLICY sales_index_lock ON sales.resale_listings FOR UPDATE TO eps_sales_index USING (true);
GRANT SELECT (id, organiser_id, token_hash, sender_id, accepted_by) ON sales.ticket_transfers TO eps_sales_index;
CREATE POLICY sales_index ON sales.ticket_transfers FOR SELECT TO eps_sales_index USING (true);
GRANT SELECT (id, organiser_id, state, window_ends_at, allocating_at, fan_id, updated_at, voided_at), UPDATE (updated_at) ON sales.waitlist_entries TO eps_sales_index;
CREATE POLICY sales_index ON sales.waitlist_entries FOR SELECT TO eps_sales_index USING (true);
CREATE POLICY sales_index_lock ON sales.waitlist_entries FOR UPDATE TO eps_sales_index USING (true);
GRANT SELECT (id, organiser_id, state, closes_at, sealed_at), UPDATE (sealed_at) ON sales.lottery_moments TO eps_sales_index;
CREATE POLICY sales_index ON sales.lottery_moments FOR SELECT TO eps_sales_index USING (true);
CREATE POLICY sales_index_lock ON sales.lottery_moments FOR UPDATE TO eps_sales_index USING (true);
GRANT SELECT (organiser_id, order_id, created_at, returned_at), UPDATE (returned_at) ON sales.upgrade_returns TO eps_sales_index;
CREATE POLICY sales_index ON sales.upgrade_returns FOR SELECT TO eps_sales_index USING (true);
CREATE POLICY sales_index_lock ON sales.upgrade_returns FOR UPDATE TO eps_sales_index USING (true);
GRANT SELECT (organiser_id, fan_id) ON sales.lottery_registrations TO eps_sales_index;
CREATE POLICY sales_index ON sales.lottery_registrations FOR SELECT TO eps_sales_index USING (true);

-- +goose StatementBegin
-- The transfer a link token opens (by the token's SHA-256): organiser and transfer only.
CREATE FUNCTION sales.transfer_by_token(p_hash bytea)
RETURNS TABLE (organiser_id uuid, transfer_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$ SELECT t.organiser_id, t.id FROM sales.ticket_transfers t WHERE t.token_hash = p_hash LIMIT 1 $fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- The organiser of a lottery (its public page opens it by id).
CREATE FUNCTION sales.lottery_organiser(p_lottery uuid) RETURNS uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$ SELECT organiser_id FROM sales.lottery_moments WHERE id = p_lottery $fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- Listings the waitlist has first call on, oldest first, skipping ones another allocator holds.
CREATE FUNCTION sales.waitlist_due(p_limit int)
RETURNS TABLE (organiser_id uuid, listing_id uuid)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$
    SELECT l.organiser_id, l.id FROM sales.resale_listings l
    WHERE l.state = 'listed' AND l.waitlist_pending
    ORDER BY l.updated_at LIMIT least(greatest(p_limit, 1), 200)
    FOR UPDATE SKIP LOCKED
$fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- Waitlist entries whose agreed window ended (voided and expired), or stuck allocating (a crash
-- between capture and completion: resolved by the capture's key).
CREATE FUNCTION sales.waitlist_stale(p_limit int)
RETURNS TABLE (organiser_id uuid, entry_id uuid)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$
    SELECT w.organiser_id, w.id FROM sales.waitlist_entries w
    WHERE (w.state = 'waiting' AND w.window_ends_at <= now())
       OR (w.state = 'allocating' AND w.allocating_at <= now() - interval '30 seconds')
       OR (w.voided_at IS NULL AND w.state IN ('left', 'expired', 'failed', 'ended') AND w.updated_at <= now() - interval '5 seconds')
    ORDER BY w.updated_at LIMIT least(greatest(p_limit, 1), 200)
    FOR UPDATE SKIP LOCKED
$fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- The organisers holding a person's step 9 data (the erasure adds them to person_organisers).
CREATE FUNCTION sales.person_resale_organisers(p_person text)
RETURNS TABLE (organiser_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$
    SELECT l.organiser_id FROM sales.resale_listings l WHERE l.seller_id = p_person OR l.buyer_id = p_person
    UNION SELECT t.organiser_id FROM sales.ticket_transfers t WHERE t.sender_id = p_person OR t.accepted_by = p_person
    UNION SELECT w.organiser_id FROM sales.waitlist_entries w WHERE w.fan_id = p_person
    UNION SELECT r.organiser_id FROM sales.lottery_registrations r WHERE r.fan_id = p_person
$fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- Events with listings on offer (the worker closes them when resale closes or is switched off).
CREATE FUNCTION sales.resale_listed_events(p_limit int)
RETURNS TABLE (organiser_id uuid, event_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$
    SELECT DISTINCT l.organiser_id, l.event_id FROM sales.resale_listings l WHERE l.state = 'listed'
    LIMIT least(greatest(p_limit, 1), 500)
$fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- Lotteries whose window closed and whose registrations are not sealed yet.
CREATE FUNCTION sales.lotteries_to_seal(p_limit int)
RETURNS TABLE (organiser_id uuid, lottery_id uuid)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$
    SELECT m.organiser_id, m.id FROM sales.lottery_moments m
    WHERE m.state = 'open' AND m.sealed_at IS NULL AND m.closes_at <= now()
    ORDER BY m.closes_at LIMIT least(greatest(p_limit, 1), 100)
    FOR UPDATE SKIP LOCKED
$fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- Upgrades whose original unit has not gone back to sale yet (30 s after payment).
CREATE FUNCTION sales.upgrade_returns_due(p_limit int)
RETURNS TABLE (organiser_id uuid, order_id uuid)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$
    SELECT u.organiser_id, u.order_id FROM sales.upgrade_returns u
    WHERE u.returned_at IS NULL AND u.created_at <= now() - interval '30 seconds'
    ORDER BY u.created_at LIMIT least(greatest(p_limit, 1), 200)
    FOR UPDATE SKIP LOCKED
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION sales.transfer_by_token(bytea) FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.lottery_organiser(uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.waitlist_due(int) FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.waitlist_stale(int) FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.person_resale_organisers(text) FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.resale_listed_events(int) FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.lotteries_to_seal(int) FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.upgrade_returns_due(int) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION sales.transfer_by_token(bytea), sales.lottery_organiser(uuid), sales.waitlist_due(int), sales.waitlist_stale(int),
    sales.person_resale_organisers(text), sales.resale_listed_events(int), sales.lotteries_to_seal(int), sales.upgrade_returns_due(int) TO eps_core;
GRANT CREATE ON SCHEMA sales TO eps_sales_index;
ALTER FUNCTION sales.transfer_by_token(bytea) OWNER TO eps_sales_index;
ALTER FUNCTION sales.lottery_organiser(uuid) OWNER TO eps_sales_index;
ALTER FUNCTION sales.waitlist_due(int) OWNER TO eps_sales_index;
ALTER FUNCTION sales.waitlist_stale(int) OWNER TO eps_sales_index;
ALTER FUNCTION sales.person_resale_organisers(text) OWNER TO eps_sales_index;
ALTER FUNCTION sales.resale_listed_events(int) OWNER TO eps_sales_index;
ALTER FUNCTION sales.lotteries_to_seal(int) OWNER TO eps_sales_index;
ALTER FUNCTION sales.upgrade_returns_due(int) OWNER TO eps_sales_index;
REVOKE CREATE ON SCHEMA sales FROM eps_sales_index;
