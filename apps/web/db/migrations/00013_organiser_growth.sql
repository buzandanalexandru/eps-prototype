-- Organiser growth (step 10; B11, G3, A4, A5). Additive only:
--   * events.shops: the event's extra shops (B11), compiled into the sale snapshot at publish
--     (rules.shops), so a live sale keeps the published shops until the next publish;
--   * organisers.marketplace_listed: the organiser's switch for the public marketplace (A4), on by
--     default;
--   * checkout_questions.purpose: a consent's purpose; marketing consents decide the default
--     audience export (G3);
--   * payment_accounts and their history (A5, simulated): who is the merchant of the organiser's
--     sales. No bank or card details are ever stored.
--   * control.marketplace_events(): the one cross-organiser read (published, listed events only),
--     a SECURITY DEFINER function owned by its own NOLOGIN NOBYPASSRLS role.

-- +goose Up
SET LOCAL lock_timeout = '5s';
LOCK TABLE control.organisers, control.events, control.checkout_questions IN ACCESS EXCLUSIVE MODE;

ALTER TABLE control.events
    ADD COLUMN shops jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(shops) = 'array' AND jsonb_array_length(shops) <= 10);
-- Opt-in (step 10 review): an organiser is listed only once it switches listing on.
ALTER TABLE control.organisers ADD COLUMN marketplace_listed boolean NOT NULL DEFAULT false;
-- The sample organisers (labelled sample data) are listed from the start.
UPDATE control.organisers SET marketplace_listed = true WHERE is_sample;
GRANT UPDATE (marketplace_listed) ON control.organisers TO eps_web;
-- The core checks that an event of a growth request is the organiser's, and reads its currency,
-- under the organiser's scope (row-level security on events applies).
GRANT SELECT (id, organiser_id, brand_id) ON control.events TO eps_core;
ALTER TABLE control.checkout_questions ADD COLUMN purpose text NOT NULL DEFAULT 'other' CHECK (purpose IN ('marketing', 'other'));

CREATE TABLE control.payment_accounts (
    organiser_id uuid        PRIMARY KEY REFERENCES control.organisers (id) ON DELETE CASCADE,
    mode         text        NOT NULL CHECK (mode IN ('platform', 'own')),
    -- The simulated provider's account reference (sim_acct_...), never a real merchant id.
    account_ref  text        CHECK (account_ref IS NULL OR account_ref ~ '^sim_acct_[a-z0-9]{12}$'),
    CHECK ((mode = 'own') = (account_ref IS NOT NULL)),
    updated_by   text        NOT NULL,
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE control.payment_account_changes (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organiser_id uuid        NOT NULL REFERENCES control.organisers (id) ON DELETE CASCADE,
    mode         text        NOT NULL CHECK (mode IN ('platform', 'own')),
    account_ref  text,
    changed_by   text        NOT NULL,
    changed_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX payment_account_changes_org_idx ON control.payment_account_changes (organiser_id, changed_at);
-- +goose StatementBegin
DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['payment_accounts', 'payment_account_changes']
    LOOP
        EXECUTE format('ALTER TABLE control.%I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE control.%I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY organiser_isolation ON control.%I
            USING (organiser_id = nullif(current_setting('app.organiser_id', true), '')::uuid)
            WITH CHECK (organiser_id = nullif(current_setting('app.organiser_id', true), '')::uuid)$p$, t);
    END LOOP;
END
$$;
-- +goose StatementEnd
GRANT SELECT, INSERT, UPDATE ON control.payment_accounts TO eps_web;
GRANT SELECT, INSERT ON control.payment_account_changes TO eps_web;

-- The marketplace (design D6): published events of listed organisers, with the public snapshot's
-- fields the page shows. No organiser net amounts, fee settings or hidden products (the same
-- stripping as control.public_snapshot), nothing of a draft, nothing of an unlisted organiser.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'eps_market_read') THEN
        CREATE ROLE eps_market_read NOLOGIN NOBYPASSRLS NOINHERIT;
    END IF;
END
$$;
-- +goose StatementEnd
GRANT eps_market_read TO CURRENT_USER WITH INHERIT FALSE, SET TRUE;
GRANT USAGE ON SCHEMA control TO eps_market_read;
GRANT SELECT (id, organiser_id, brand_id, live_snapshot_version, ends_at, starts_at) ON control.events TO eps_market_read;
CREATE POLICY market_read ON control.events FOR SELECT TO eps_market_read USING (live_snapshot_version IS NOT NULL);
GRANT SELECT (event_id, organiser_id, version, document) ON control.sale_snapshots TO eps_market_read;
CREATE POLICY market_read ON control.sale_snapshots FOR SELECT TO eps_market_read USING (true);
GRANT SELECT (id, name, is_sample, marketplace_listed) ON control.organisers TO eps_market_read;
CREATE POLICY market_read ON control.organisers FOR SELECT TO eps_market_read USING (marketplace_listed);
GRANT SELECT (id, organiser_id, slug, name) ON control.brands TO eps_market_read;
CREATE POLICY market_read ON control.brands FOR SELECT TO eps_market_read USING (true);
GRANT SELECT (brand_id, live_version_id) ON control.storefronts TO eps_market_read;
CREATE POLICY market_read ON control.storefronts FOR SELECT TO eps_market_read USING (live_version_id IS NOT NULL);

-- +goose StatementBegin
CREATE FUNCTION control.marketplace_events(p_limit int, p_offset int)
RETURNS TABLE (event_id uuid, brand_slug text, brand_name text, organiser_name text, is_sample boolean, document jsonb)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $fn$
    SELECT e.id, b.slug, b.name, o.name, o.is_sample,
           jsonb_set(s.document - 'fee', '{products}', coalesce((
               SELECT jsonb_agg((p - 'priceSteps') || jsonb_build_object('priceSteps',
                          (SELECT coalesce(jsonb_agg(st - 'organiserNetMinor' ORDER BY (st ->> 'index')::int), '[]'::jsonb)
                           FROM jsonb_array_elements(p -> 'priceSteps') st))
                      ORDER BY ord)
               FROM jsonb_array_elements(s.document -> 'products') WITH ORDINALITY AS x(p, ord)
               WHERE (p ->> 'visible')::boolean), '[]'::jsonb))
    FROM control.events e
    JOIN control.sale_snapshots s ON s.event_id = e.id AND s.version = e.live_snapshot_version
    JOIN control.organisers o ON o.id = e.organiser_id AND o.marketplace_listed
    JOIN control.brands b ON b.id = e.brand_id AND b.organiser_id = e.organiser_id
    JOIN control.storefronts f ON f.brand_id = b.id AND f.live_version_id IS NOT NULL
    WHERE e.live_snapshot_version IS NOT NULL AND e.ends_at > now()
    ORDER BY e.starts_at, e.id
    LIMIT least(greatest(p_limit, 1), 60) OFFSET least(greatest(p_offset, 0), 10000)
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control.marketplace_events(int, int) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control.marketplace_events(int, int) TO eps_web;
GRANT CREATE ON SCHEMA control TO eps_market_read;
ALTER FUNCTION control.marketplace_events(int, int) OWNER TO eps_market_read;
REVOKE CREATE ON SCHEMA control FROM eps_market_read;
