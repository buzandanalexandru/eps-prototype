-- Squad buy (step 8; F1, O7). Additive only: one nullable column on sales.orders, two new tables
-- and SECURITY DEFINER functions. Every new table is organiser data: organiser_id NOT NULL,
-- row-level security enabled and forced, one organiser policy, composite foreign keys
-- (organiser_id, id).
--
-- A squad is N seat orders of one unit each (design D1): every seat's stock is one inventory hold
-- (hold id = the seat's first order id, kept in squad_seats.hold_ref) that the seat's current
-- order carries; a friend who joins gets a fresh order that takes the same hold over.
--
-- The existing table this migration needs a lock on (sales.orders: the new column and the seats'
-- foreign key) is locked first with a short lock timeout; cmd/migrate retries the whole migration
-- on a lock timeout or a deadlock (SQLSTATE 55P03 / 40P01).

-- +goose Up
SET LOCAL lock_timeout = '5s';
LOCK TABLE sales.orders IN ACCESS EXCLUSIVE MODE;

-- The squad a seat order belongs to (null for every other order): a late success on a released
-- seat is refunded, never re-taken (design D5).
ALTER TABLE sales.orders ADD COLUMN squad_id uuid;

CREATE TABLE sales.squads (
    id               uuid        NOT NULL,
    organiser_id     uuid        NOT NULL,
    event_id         uuid        NOT NULL,
    snapshot_version int         NOT NULL CHECK (snapshot_version >= 1),
    sale_id          uuid,
    product_id       uuid        NOT NULL,
    instance_id      text        CHECK (instance_id IS NULL OR length(instance_id) <= 200),
    size             int         NOT NULL CHECK (size BETWEEN 2 AND 10),
    leader_kind      text        NOT NULL CHECK (leader_kind IN ('account', 'guest')),
    leader_id        text        NOT NULL CHECK (length(leader_id) BETWEEN 1 AND 200),
    -- The first name or initials the leader chose (D8); null after the leader's erasure.
    leader_name      text        CHECK (leader_name IS NULL OR length(leader_name) BETWEEN 1 AND 40),
    state            text        NOT NULL CHECK (state IN ('forming', 'active', 'complete', 'closed', 'expired')),
    window_minutes   int         NOT NULL CHECK (window_minutes BETWEEN 10 AND 2880),
    -- Forming: the leader's hold deadline; active and after: the squad deadline.
    deadline         timestamptz NOT NULL,
    -- When the worker's sweep looks at the squad next (now() after a seat's payment).
    check_at         timestamptz NOT NULL,
    unit_all_in_minor bigint     NOT NULL CHECK (unit_all_in_minor >= 0),
    currency         text        NOT NULL CHECK (currency IN ('RON', 'EUR')),
    locale           text        NOT NULL DEFAULT 'ro' CHECK (locale IN ('ro', 'en')),
    created_at       timestamptz NOT NULL DEFAULT now(),
    -- Bumped by every change a squad page shows (review D-f: a poll answers "unchanged" cheaply).
    updated_at       timestamptz NOT NULL DEFAULT now(),
    activated_at     timestamptz,
    ended_at         timestamptz,
    PRIMARY KEY (organiser_id, id),
    UNIQUE (id)
);
CREATE INDEX squads_check_idx ON sales.squads (check_at) WHERE state IN ('forming', 'active');
CREATE INDEX squads_leader_idx ON sales.squads (organiser_id, event_id, leader_id);

CREATE TABLE sales.squad_seats (
    organiser_id      uuid        NOT NULL,
    squad_id          uuid        NOT NULL,
    seat_no           int         NOT NULL CHECK (seat_no BETWEEN 1 AND 10),
    -- The inventory hold that carries this seat's unit, for the squad's whole life.
    hold_ref          text        NOT NULL CHECK (length(hold_ref) BETWEEN 1 AND 80),
    -- The seat's current order (the leader's own order for seat 1).
    order_id          uuid        NOT NULL,
    -- SHA-256 of the seat link's token (D3); null for seat 1 (the leader's own).
    token_hash        bytea       CHECK (token_hash IS NULL OR length(token_hash) = 32),
    token_version     int         NOT NULL DEFAULT 1 CHECK (token_version BETWEEN 1 AND 1000),
    -- Who joined (the current order's buyer) and until when nobody else may join (D4).
    payer_id          text        CHECK (payer_id IS NULL OR length(payer_id) <= 200),
    lock_until        timestamptz,
    display_name      text        CHECK (display_name IS NULL OR length(display_name) BETWEEN 1 AND 40),
    covered           boolean     NOT NULL DEFAULT false,
    -- The last friend who took the seat (review D-c: they may claim its covered ticket directly).
    last_joined_by    text        CHECK (last_joined_by IS NULL OR length(last_joined_by) <= 200),
    -- Someone else asked for the covered ticket; the leader gives it (review D-c).
    claim_requested_by   text        CHECK (claim_requested_by IS NULL OR length(claim_requested_by) <= 200),
    claim_requested_name text        CHECK (claim_requested_name IS NULL OR length(claim_requested_name) BETWEEN 1 AND 40),
    claim_requested_at   timestamptz,
    -- The requester's cap identity hashes (the leader's "Give" checks their cap with them).
    claim_requested_ids  text        CHECK (claim_requested_ids IS NULL OR length(claim_requested_ids) <= 400),
    paid_at           timestamptz,
    released_at       timestamptz,
    -- A covered seat claimed by the friend (D6): the ticket reissued to them.
    claimed_by        text        CHECK (claimed_by IS NULL OR length(claimed_by) <= 200),
    claimed_ticket_id uuid,
    claimed_at        timestamptz,
    PRIMARY KEY (organiser_id, squad_id, seat_no),
    FOREIGN KEY (organiser_id, squad_id) REFERENCES sales.squads (organiser_id, id),
    FOREIGN KEY (organiser_id, order_id) REFERENCES sales.orders (organiser_id, id)
);
CREATE UNIQUE INDEX squad_seats_token_idx ON sales.squad_seats (token_hash) WHERE token_hash IS NOT NULL;
CREATE UNIQUE INDEX squad_seats_hold_idx ON sales.squad_seats (organiser_id, hold_ref);
CREATE INDEX squad_seats_order_idx ON sales.squad_seats (organiser_id, order_id);
CREATE INDEX squad_seats_claimed_idx ON sales.squad_seats (organiser_id, claimed_ticket_id) WHERE claimed_ticket_id IS NOT NULL;

-- +goose StatementBegin
DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['squads', 'squad_seats']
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

-- The index role reads ids, organisers, states and the lookup columns only (spec-map rule).
GRANT SELECT (id, organiser_id, state, check_at, updated_at), UPDATE (check_at) ON sales.squads TO eps_sales_index;
CREATE POLICY sales_index ON sales.squads FOR SELECT TO eps_sales_index USING (true);
-- squads_due locks the rows it hands out (FOR UPDATE SKIP LOCKED needs an UPDATE policy too).
CREATE POLICY sales_index_lock ON sales.squads FOR UPDATE TO eps_sales_index USING (true);
GRANT SELECT (organiser_id, squad_id, seat_no, token_hash) ON sales.squad_seats TO eps_sales_index;
CREATE POLICY sales_index ON sales.squad_seats FOR SELECT TO eps_sales_index USING (true);

-- +goose StatementBegin
-- The organiser of a squad (the leader and members open it by id; the core then reads it under
-- that organiser's scope and checks the caller belongs to it).
CREATE FUNCTION sales.squad_organiser(p_squad uuid) RETURNS uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$ SELECT organiser_id FROM sales.squads WHERE id = p_squad $fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- The seat a link token opens (by the token's SHA-256): organiser, squad and seat only.
CREATE FUNCTION sales.squad_seat_by_token(p_hash bytea)
RETURNS TABLE (organiser_id uuid, squad_id uuid, seat_no int)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$ SELECT s.organiser_id, s.squad_id, s.seat_no FROM sales.squad_seats s WHERE s.token_hash = p_hash LIMIT 1 $fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- Squads the worker's sweep should look at now (a seat paid, a deadline passed), oldest first,
-- skipping squads another transaction is settling (review D-g).
CREATE FUNCTION sales.squads_due(p_limit int)
RETURNS TABLE (organiser_id uuid, squad_id uuid)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$
    SELECT q.organiser_id, q.id FROM sales.squads q
    WHERE q.state IN ('forming', 'active') AND q.check_at <= now()
    ORDER BY q.check_at LIMIT least(greatest(p_limit, 1), 500)
    FOR UPDATE SKIP LOCKED
$fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- The organiser of a squad and whether it changed since a version a page holds (review D-f: one
-- cheap answer per poll when nothing changed).
CREATE FUNCTION sales.squad_version(p_squad uuid)
RETURNS TABLE (organiser_id uuid, updated_at timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$ SELECT organiser_id, updated_at FROM sales.squads WHERE id = p_squad $fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- Squads still forming or active (a gauge).
CREATE FUNCTION sales.squads_open()
RETURNS TABLE (forming bigint, active bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$
    SELECT count(*) FILTER (WHERE state = 'forming'), count(*) FILTER (WHERE state = 'active')
    FROM sales.squads WHERE state IN ('forming', 'active')
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION sales.squad_organiser(uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.squad_seat_by_token(bytea) FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.squads_due(int) FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.squads_open() FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.squad_version(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION sales.squad_organiser(uuid), sales.squad_seat_by_token(bytea), sales.squads_due(int), sales.squads_open(), sales.squad_version(uuid) TO eps_core;
GRANT CREATE ON SCHEMA sales TO eps_sales_index;
ALTER FUNCTION sales.squad_organiser(uuid) OWNER TO eps_sales_index;
ALTER FUNCTION sales.squad_seat_by_token(bytea) OWNER TO eps_sales_index;
ALTER FUNCTION sales.squads_due(int) OWNER TO eps_sales_index;
ALTER FUNCTION sales.squads_open() OWNER TO eps_sales_index;
ALTER FUNCTION sales.squad_version(uuid) OWNER TO eps_sales_index;
REVOKE CREATE ON SCHEMA sales FROM eps_sales_index;
