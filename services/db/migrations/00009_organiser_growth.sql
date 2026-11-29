-- Organiser growth (step 10; G1, C6, G3, G5, B11, A5). Additive only: nullable or defaulted columns
-- on sales.orders and sales.order_lines (no rewrite, no scan), new tables and SECURITY DEFINER
-- functions. Every new table is organiser data: organiser_id NOT NULL, row-level security enabled
-- and forced, one organiser policy, composite foreign keys (organiser_id, id) so a row never points
-- at another organiser's row. The orders indexes and the foreign keys' validation come in 00010
-- (built concurrently, validated without blocking writes).
--
-- The existing tables this migration needs a lock on are locked first, in one statement in a fixed
-- order, with a short lock timeout; cmd/migrate retries the whole migration on a lock timeout or a
-- deadlock (SQLSTATE 55P03 / 40P01).

-- +goose Up
SET LOCAL lock_timeout = '5s';
LOCK TABLE sales.orders, sales.order_lines IN ACCESS EXCLUSIVE MODE;

-- Promoters, influencers and partners of one event (design D2), with their commission rate.
CREATE TABLE sales.promoters (
    id             uuid        NOT NULL,
    organiser_id   uuid        NOT NULL,
    event_id       uuid        NOT NULL,
    name           text        NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 80),
    kind           text        NOT NULL CHECK (kind IN ('influencer', 'promoter', 'partner')),
    commission_bps int         NOT NULL CHECK (commission_bps BETWEEN 0 AND 5000),
    created_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organiser_id, id),
    UNIQUE (id)
);
CREATE INDEX promoters_event_idx ON sales.promoters (organiser_id, event_id);

-- Promo, influencer (a promoter's discount) and access codes, case-insensitive and unique per
-- event (stored upper case). A discount is a percentage or an amount off each unit, never below
-- the organiser's own share; an access code opens an access-only shop and may unlock hidden
-- products.
CREATE TABLE sales.promo_codes (
    id                 uuid        NOT NULL,
    organiser_id       uuid        NOT NULL,
    event_id           uuid        NOT NULL,
    code               text        NOT NULL CHECK (code ~ '^[A-Z0-9][A-Z0-9_-]{4,31}$'),
    kind               text        NOT NULL CHECK (kind IN ('discount', 'access')),
    promoter_id        uuid,
    percent_bps        int         CHECK (percent_bps IS NULL OR percent_bps BETWEEN 1 AND 10000),
    amount_minor       bigint      CHECK (amount_minor IS NULL OR amount_minor >= 1),
    -- Products the discount applies to (empty: every ticket product, add-ons excluded).
    product_ids        uuid[]      NOT NULL DEFAULT '{}',
    -- Access codes: the shop they open (null: no shop) and hidden products they unlock.
    shop               text        CHECK (shop IS NULL OR shop ~ '^[a-z0-9][a-z0-9-]{0,39}$'),
    unlock_product_ids uuid[]      NOT NULL DEFAULT '{}',
    max_uses           int         CHECK (max_uses IS NULL OR max_uses BETWEEN 1 AND 1000000),
    -- Live and paid non-rehearsal orders using a limited code (kept by a trigger on sales.orders;
    -- step 10 review: the hold reads it under the code's row lock instead of counting orders).
    uses               int         NOT NULL DEFAULT 0 CHECK (uses >= 0),
    starts_at          timestamptz,
    ends_at            timestamptz,
    disabled_at        timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    CHECK (kind <> 'discount' OR ((percent_bps IS NULL) <> (amount_minor IS NULL))),
    CHECK (kind <> 'access' OR (percent_bps IS NULL AND amount_minor IS NULL AND (shop IS NOT NULL OR cardinality(unlock_product_ids) > 0))),
    CHECK (starts_at IS NULL OR ends_at IS NULL OR starts_at < ends_at),
    PRIMARY KEY (organiser_id, id),
    UNIQUE (id),
    UNIQUE (organiser_id, event_id, code),
    FOREIGN KEY (organiser_id, promoter_id) REFERENCES sales.promoters (organiser_id, id)
);

-- Tracked links: /s/<brand>/<locale>/e/<event>[/<shop>]?ref=<slug>.
CREATE TABLE sales.promo_links (
    id           uuid        NOT NULL,
    organiser_id uuid        NOT NULL,
    event_id     uuid        NOT NULL,
    promoter_id  uuid        NOT NULL,
    slug         text        NOT NULL CHECK (slug ~ '^[a-z0-9]{8,24}$'),
    shop         text        CHECK (shop IS NULL OR shop ~ '^[a-z0-9][a-z0-9-]{0,39}$'),
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organiser_id, id),
    UNIQUE (id),
    UNIQUE (organiser_id, event_id, slug),
    FOREIGN KEY (organiser_id, promoter_id) REFERENCES sales.promoters (organiser_id, id)
);

-- Commission marked paid to a promoter: a record only, no money moves (design D2).
CREATE TABLE sales.promoter_payout_marks (
    id           uuid        NOT NULL DEFAULT gen_random_uuid(),
    organiser_id uuid        NOT NULL,
    promoter_id  uuid        NOT NULL,
    currency     text        NOT NULL CHECK (currency IN ('RON', 'EUR')),
    amount_minor bigint      NOT NULL CHECK (amount_minor >= 1),
    marked_by    text        NOT NULL CHECK (length(marked_by) BETWEEN 1 AND 200),
    marked_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organiser_id, id),
    FOREIGN KEY (organiser_id, promoter_id) REFERENCES sales.promoters (organiser_id, id)
);

-- A promoter's revocable read-only stats link: a 128-bit token, stored only as its SHA-256.
CREATE TABLE sales.promoter_stats_links (
    id           uuid        NOT NULL DEFAULT gen_random_uuid(),
    organiser_id uuid        NOT NULL,
    promoter_id  uuid        NOT NULL,
    token_hash   bytea       NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    created_at   timestamptz NOT NULL DEFAULT now(),
    revoked_at   timestamptz,
    PRIMARY KEY (organiser_id, id),
    FOREIGN KEY (organiser_id, promoter_id) REFERENCES sales.promoters (organiser_id, id)
);
CREATE INDEX promoter_stats_links_promoter_idx ON sales.promoter_stats_links (organiser_id, promoter_id);

-- What an order was sold through (design D2): the shop, the attribution (decided once, at hold
-- time) and the discount inside its total.
ALTER TABLE sales.orders ADD COLUMN channel text,
    ADD COLUMN promoter_id uuid,
    ADD COLUMN attr_source text,
    ADD COLUMN code_id uuid,
    ADD COLUMN link_id uuid,
    ADD COLUMN discount_minor bigint NOT NULL DEFAULT 0;
ALTER TABLE sales.orders ADD CONSTRAINT orders_channel_check CHECK (channel IS NULL OR channel ~ '^[a-z0-9][a-z0-9-]{0,39}$') NOT VALID;
ALTER TABLE sales.orders ADD CONSTRAINT orders_attr_check CHECK (attr_source IS NULL OR (attr_source IN ('code', 'link') AND promoter_id IS NOT NULL)) NOT VALID;
ALTER TABLE sales.orders ADD CONSTRAINT orders_discount_check CHECK (discount_minor >= 0) NOT VALID;
ALTER TABLE sales.order_lines ADD COLUMN unit_discount_minor bigint NOT NULL DEFAULT 0,
    -- Whether the line's product is a ticket (not an add-on), recorded at hold time so the roll-up
    -- never needs the order's snapshot (step 10 review: a rehearsal's copy can be gone). Null on
    -- lines held before step 10.
    ADD COLUMN unit_is_ticket boolean;
ALTER TABLE sales.order_lines ADD CONSTRAINT order_lines_discount_check CHECK (unit_discount_minor >= 0) NOT VALID;

-- A limited code's uses follow its orders' states (live or paid, never rehearsals): a hold takes a
-- use, an order that expires, is cancelled or refunded gives it back, a late payment that revives
-- an order takes it again (the checkout checks the limit first). Runs as the caller (RLS applies).
-- +goose StatementBegin
CREATE FUNCTION sales.promo_code_uses() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $fn$
DECLARE
    was boolean := false;
    now_ boolean := NEW.state IN ('held', 'paying', 'payment_failed', 'paid', 'issued') AND NOT NEW.rehearsal;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        was := OLD.state IN ('held', 'paying', 'payment_failed', 'paid', 'issued') AND NOT OLD.rehearsal;
    END IF;
    IF was <> now_ THEN
        UPDATE sales.promo_codes SET uses = greatest(uses + CASE WHEN now_ THEN 1 ELSE -1 END, 0)
        WHERE organiser_id = NEW.organiser_id AND id = NEW.code_id AND max_uses IS NOT NULL;
    END IF;
    RETURN NULL;
END
$fn$;
-- +goose StatementEnd
CREATE TRIGGER orders_promo_code_uses AFTER INSERT OR UPDATE OF state ON sales.orders
    FOR EACH ROW WHEN (NEW.code_id IS NOT NULL) EXECUTE FUNCTION sales.promo_code_uses();

-- The consents a buyer gave at checkout, with the wording shown and the time (design D5).
CREATE TABLE sales.order_consents (
    organiser_id uuid        NOT NULL,
    order_id     uuid        NOT NULL,
    question_id  text        NOT NULL CHECK (length(question_id) BETWEEN 1 AND 64),
    purpose      text        NOT NULL CHECK (purpose IN ('marketing', 'other')),
    wording      jsonb       NOT NULL CHECK (jsonb_typeof(wording) = 'object'),
    granted      boolean     NOT NULL,
    recorded_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organiser_id, order_id, question_id),
    FOREIGN KEY (organiser_id, order_id) REFERENCES sales.orders (organiser_id, id) ON DELETE CASCADE
);

-- The sales roll-up (design D2, D3). Each counted order's contribution, recomputed from the order
-- itself on every event about it (redeliveries and claimed retries change nothing), and the hourly
-- buckets it adds to. Rows with product_id null are whole orders; rows with a product are lines.
CREATE TABLE sales.rollup_orders (
    organiser_id uuid        NOT NULL,
    order_id     uuid        NOT NULL,
    state        text        NOT NULL,
    rows         jsonb       NOT NULL DEFAULT '[]'::jsonb,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organiser_id, order_id)
);
CREATE TABLE sales.rollup_hourly (
    organiser_id uuid        NOT NULL,
    event_id     uuid        NOT NULL,
    hour         timestamptz NOT NULL,
    kind         text        NOT NULL CHECK (kind IN ('sale', 'resale', 'upgrade')),
    simulated    boolean     NOT NULL,
    channel      text        NOT NULL DEFAULT '',
    product_id   uuid,
    promoter_id  uuid,
    currency     text        NOT NULL CHECK (currency IN ('RON', 'EUR')),
    orders       bigint      NOT NULL DEFAULT 0,
    tickets      bigint      NOT NULL DEFAULT 0,
    gross_minor  bigint      NOT NULL DEFAULT 0,
    fee_minor    bigint      NOT NULL DEFAULT 0,
    net_minor    bigint      NOT NULL DEFAULT 0,
    discount_minor bigint    NOT NULL DEFAULT 0,
    CONSTRAINT rollup_hourly_key UNIQUE NULLS NOT DISTINCT (organiser_id, event_id, hour, kind, simulated, channel, product_id, promoter_id, currency)
);
CREATE INDEX rollup_hourly_event_idx ON sales.rollup_hourly (organiser_id, event_id, hour);

-- Audience exports (design D5): who exported what, and when.
CREATE TABLE sales.audience_exports (
    id           uuid        NOT NULL DEFAULT gen_random_uuid(),
    organiser_id uuid        NOT NULL,
    actor        text        NOT NULL CHECK (length(actor) BETWEEN 1 AND 200),
    role         text        NOT NULL,
    scope        text        NOT NULL CHECK (scope IN ('consenting', 'all')),
    -- 'list' for a screen page, 'export' for a CSV part; the cursor the server read after.
    kind         text        NOT NULL DEFAULT 'export' CHECK (kind IN ('list', 'export')),
    cursor       text        NOT NULL DEFAULT '' CHECK (length(cursor) <= 200),
    rows         int         NOT NULL CHECK (rows >= 0),
    at           timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organiser_id, id)
);

-- Webhook endpoints (design D4): an HTTPS address, its event types and its signing secret,
-- encrypted with WEBHOOK_SECRET_KEY (AES-256-GCM). After a rotation the previous secret also signs
-- for 24 hours.
CREATE TABLE sales.webhook_endpoints (
    id                   uuid        NOT NULL,
    organiser_id         uuid        NOT NULL,
    url                  text        NOT NULL CHECK (length(url) BETWEEN 8 AND 500),
    event_types          text[]      NOT NULL CHECK (cardinality(event_types) BETWEEN 1 AND 10),
    secret_ct            bytea       NOT NULL,
    prev_secret_ct       bytea,
    prev_valid_until     timestamptz,
    state                text        NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'disabled')),
    consecutive_failures int         NOT NULL DEFAULT 0,
    -- Deliveries waiting (capped per endpoint, step 10 review).
    pending_count        int         NOT NULL DEFAULT 0,
    disabled_reason      text        CHECK (disabled_reason IS NULL OR length(disabled_reason) <= 80),
    created_at           timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organiser_id, id),
    UNIQUE (id)
);
-- One delivery per event and endpoint (at least once; receivers deduplicate on the event id). The
-- attempt log holds at most the last 12 attempts.
CREATE TABLE sales.webhook_deliveries (
    id           uuid        NOT NULL DEFAULT gen_random_uuid(),
    organiser_id uuid        NOT NULL,
    endpoint_id  uuid        NOT NULL,
    event_id     uuid        NOT NULL,
    event_type   text        NOT NULL CHECK (event_type ~ '^[a-z_]+\.[a-z_]+$'),
    payload      jsonb       NOT NULL,
    state        text        NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'delivered', 'failed')),
    attempts     int         NOT NULL DEFAULT 0,
    next_at      timestamptz NOT NULL DEFAULT now(),
    last_status  int,
    last_error   text        CHECK (last_error IS NULL OR length(last_error) <= 200),
    log          jsonb       NOT NULL DEFAULT '[]'::jsonb,
    created_at   timestamptz NOT NULL DEFAULT now(),
    delivered_at timestamptz,
    redelivered_at timestamptz,
    PRIMARY KEY (organiser_id, id),
    UNIQUE (id),
    UNIQUE (organiser_id, endpoint_id, event_id),
    FOREIGN KEY (organiser_id, endpoint_id) REFERENCES sales.webhook_endpoints (organiser_id, id) ON DELETE CASCADE
);
CREATE INDEX webhook_deliveries_due_idx ON sales.webhook_deliveries (endpoint_id, next_at) WHERE state = 'pending';
CREATE INDEX webhook_deliveries_endpoint_idx ON sales.webhook_deliveries (organiser_id, endpoint_id, created_at DESC);
-- Payout weeks once paid (simulated) are frozen (step 10 review): later refunds or late payments of
-- a frozen week show as an adjustment, never by changing a paid week.
CREATE TABLE sales.payout_weeks (
    organiser_id uuid        NOT NULL,
    week_start   date        NOT NULL,
    currency     text        NOT NULL CHECK (currency IN ('RON', 'EUR')),
    net_minor    bigint      NOT NULL,
    orders       bigint      NOT NULL,
    frozen_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organiser_id, week_start, currency)
);
-- The built-in demo receiver's last verified receipts (sample organisers only).
CREATE TABLE sales.webhook_sink_receipts (
    id           uuid        NOT NULL DEFAULT gen_random_uuid(),
    organiser_id uuid        NOT NULL,
    endpoint_id  uuid        NOT NULL,
    event_id     text        NOT NULL CHECK (length(event_id) <= 64),
    event_type   text        NOT NULL CHECK (length(event_type) <= 64),
    verified     boolean     NOT NULL,
    received_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organiser_id, id),
    FOREIGN KEY (organiser_id, endpoint_id) REFERENCES sales.webhook_endpoints (organiser_id, id) ON DELETE CASCADE
);
CREATE INDEX webhook_sink_receipts_endpoint_idx ON sales.webhook_sink_receipts (organiser_id, endpoint_id, received_at DESC);

-- +goose StatementBegin
DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['promoters', 'promo_codes', 'promo_links', 'promoter_payout_marks', 'promoter_stats_links',
        'order_consents', 'rollup_orders', 'rollup_hourly', 'audience_exports', 'webhook_endpoints', 'webhook_deliveries',
        'webhook_sink_receipts', 'payout_weeks']
    LOOP
        EXECUTE format('ALTER TABLE sales.%I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE sales.%I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY organiser_isolation ON sales.%I
            USING (organiser_id = nullif(current_setting('app.organiser_id', true), '')::uuid)
            WITH CHECK (organiser_id = nullif(current_setting('app.organiser_id', true), '')::uuid)$p$, t);
        EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON sales.%I TO eps_core', t);
        EXECUTE format('REVOKE ALL ON sales.%I FROM eps_web', t);
    END LOOP;
END
$$;
-- +goose StatementEnd
-- Audit rows are never rewritten by the core (consents may be: a fan withdraws one).
REVOKE UPDATE, DELETE ON sales.audience_exports FROM eps_core;

-- Cross-organiser index functions (spec map rule), owned by eps_sales_index, each returning only ids
-- and the organiser they belong to.
GRANT SELECT (organiser_id, id, promoter_id, revoked_at, token_hash) ON sales.promoter_stats_links TO eps_sales_index;
CREATE POLICY sales_index ON sales.promoter_stats_links FOR SELECT TO eps_sales_index USING (true);
GRANT SELECT (organiser_id, id, endpoint_id, state, next_at) ON sales.webhook_deliveries TO eps_sales_index;
CREATE POLICY sales_index ON sales.webhook_deliveries FOR SELECT TO eps_sales_index USING (true);
GRANT SELECT (organiser_id, id, state) ON sales.webhook_endpoints TO eps_sales_index;
CREATE POLICY sales_index ON sales.webhook_endpoints FOR SELECT TO eps_sales_index USING (true);
GRANT SELECT (organiser_id, order_id, state) ON sales.rollup_orders TO eps_sales_index;
CREATE POLICY sales_index ON sales.rollup_orders FOR SELECT TO eps_sales_index USING (true);

-- +goose StatementBegin
-- The promoter a stats link shows (a revoked or unknown link: nothing).
CREATE FUNCTION sales.promoter_stats_link(p_hash bytea)
RETURNS TABLE (organiser_id uuid, promoter_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$
    SELECT l.organiser_id, l.promoter_id FROM sales.promoter_stats_links l
    WHERE l.token_hash = p_hash AND l.revoked_at IS NULL
$fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- Webhook deliveries due now (step 10 review: fair): ranked per active endpoint first (at most
-- p_per_endpoint each, by an index per endpoint), then at most p_per_org per organiser, round robin
-- by rank, and only then the global limit; a disabled endpoint's backlog is never read.
CREATE FUNCTION sales.webhook_due(p_limit int, p_per_endpoint int)
RETURNS TABLE (organiser_id uuid, delivery_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$
    SELECT y.organiser_id, y.id FROM (
        SELECT x.organiser_id, x.id, x.next_at, row_number() OVER (PARTITION BY x.organiser_id ORDER BY x.next_at) AS r
        FROM sales.webhook_endpoints e
        CROSS JOIN LATERAL (
            SELECT d.organiser_id, d.id, d.next_at FROM sales.webhook_deliveries d
            WHERE d.endpoint_id = e.id AND d.state = 'pending' AND d.next_at <= now()
            ORDER BY d.next_at LIMIT greatest(p_per_endpoint, 1)) x
        WHERE e.state = 'active'
    ) y WHERE y.r <= 2 * greatest(p_per_endpoint, 1)
    ORDER BY y.r, y.next_at LIMIT least(greatest(p_limit, 1), 200)
$fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- Paid orders changed since p_since (step 10 review: by updated_at, so a late refund of an old
-- order is found) whose roll-up contribution is missing or older than the order's state (the
-- roll-up's backstop and its backfill after a cold start): ids only, after a cursor.
CREATE FUNCTION sales.rollup_drift(p_since timestamptz, p_after uuid, p_limit int)
RETURNS TABLE (organiser_id uuid, order_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$
    SELECT o.organiser_id, o.id FROM sales.orders o
    LEFT JOIN sales.rollup_orders r ON r.organiser_id = o.organiser_id AND r.order_id = o.id
    WHERE o.paid_at IS NOT NULL AND o.updated_at >= p_since AND (p_after IS NULL OR o.id > p_after)
      AND (r.order_id IS NULL OR r.state <> o.state)
    ORDER BY o.id LIMIT least(greatest(p_limit, 1), 1000)
$fn$;
-- +goose StatementEnd
-- +goose StatementBegin
-- The webhook backlog for the worker's gauges: deliveries due now on active endpoints, and the
-- oldest one's wait in seconds.
CREATE FUNCTION sales.webhook_backlog()
RETURNS TABLE (due bigint, oldest_seconds double precision)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$
    SELECT count(*), coalesce(extract(epoch FROM now() - min(d.next_at)), 0)::double precision
    FROM sales.webhook_deliveries d JOIN sales.webhook_endpoints e ON e.organiser_id = d.organiser_id AND e.id = d.endpoint_id AND e.state = 'active'
    WHERE d.state = 'pending' AND d.next_at <= now()
$fn$;
-- +goose StatementEnd
GRANT SELECT (paid_at, updated_at) ON sales.orders TO eps_sales_index;
REVOKE ALL ON FUNCTION sales.promoter_stats_link(bytea) FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.webhook_due(int, int) FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.rollup_drift(timestamptz, uuid, int) FROM PUBLIC;
REVOKE ALL ON FUNCTION sales.webhook_backlog() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION sales.webhook_backlog() TO eps_core;
GRANT EXECUTE ON FUNCTION sales.promoter_stats_link(bytea), sales.webhook_due(int, int), sales.rollup_drift(timestamptz, uuid, int) TO eps_core;
GRANT CREATE ON SCHEMA sales TO eps_sales_index;
ALTER FUNCTION sales.promoter_stats_link(bytea) OWNER TO eps_sales_index;
ALTER FUNCTION sales.webhook_due(int, int) OWNER TO eps_sales_index;
ALTER FUNCTION sales.rollup_drift(timestamptz, uuid, int) OWNER TO eps_sales_index;
ALTER FUNCTION sales.webhook_backlog() OWNER TO eps_sales_index;
REVOKE CREATE ON SCHEMA sales FROM eps_sales_index;

-- +goose Down
SELECT 1;
