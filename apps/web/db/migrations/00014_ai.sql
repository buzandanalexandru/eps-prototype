-- AI (step 11; H1 to H3, U4). Additive only, no change to an existing table:
--   * ai_drafts: one row per event the organiser copilot drafted (the brief, the model, who ran it),
--     organiser-scoped with forced row-level security; removed with its event (GDPR: the brief is
--     the organiser's own text and goes with the draft);
--   * ai_rate: platform counters for the AI rate limits and daily cost budgets, keyed by a bucket
--     name per window. Buckets hold hashes and ids only (an address is stored as a keyed hash,
--     never in clear), so the table holds no personal data; old windows are deleted as they pass.
-- Existing tables touched: control.events (a composite foreign key) and control.storefront_versions
-- (the copilot marks the draft it wrote: UPDATE on its source column), locked first in that order.

-- +goose Up
SET LOCAL lock_timeout = '5s';
LOCK TABLE control.events, control.storefront_versions IN SHARE ROW EXCLUSIVE MODE;

-- The copilot marks a draft it wrote as source 'ai' (published versions stay immutable: the
-- storefront_versions_guard trigger refuses any change to them).
GRANT UPDATE (source) ON control.storefront_versions TO eps_web;

CREATE TABLE control.ai_drafts (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organiser_id uuid        NOT NULL REFERENCES control.organisers (id) ON DELETE CASCADE,
    event_id     uuid        NOT NULL,
    brief        text        NOT NULL CHECK (char_length(brief) BETWEEN 1 AND 2000),
    model        text        NOT NULL CHECK (char_length(model) BETWEEN 1 AND 80),
    -- The canned demo model (no API key on this deployment), never presented as Claude.
    demo         boolean     NOT NULL,
    storefront   text        NOT NULL CHECK (storefront IN ('replaced', 'event_page_added')),
    created_by   text        REFERENCES control."user" ("id") ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organiser_id, event_id),
    FOREIGN KEY (organiser_id, event_id) REFERENCES control.events (organiser_id, id) ON DELETE CASCADE
);
CREATE INDEX ai_drafts_created_by_idx ON control.ai_drafts (created_by);
ALTER TABLE control.ai_drafts ENABLE ROW LEVEL SECURITY;
ALTER TABLE control.ai_drafts FORCE ROW LEVEL SECURITY;
CREATE POLICY organiser_isolation ON control.ai_drafts
    USING (organiser_id = nullif(current_setting('app.organiser_id', true), '')::uuid)
    WITH CHECK (organiser_id = nullif(current_setting('app.organiser_id', true), '')::uuid);
GRANT SELECT, INSERT, DELETE ON control.ai_drafts TO eps_web;

CREATE TABLE control.ai_rate (
    bucket       text        NOT NULL CHECK (bucket ~ '^[a-z_]+:[A-Za-z0-9:_-]{1,120}$'),
    window_start timestamptz NOT NULL,
    count        bigint      NOT NULL DEFAULT 0 CHECK (count >= 0),
    PRIMARY KEY (bucket, window_start)
);
CREATE INDEX ai_rate_window_idx ON control.ai_rate (window_start);
GRANT SELECT, INSERT, UPDATE, DELETE ON control.ai_rate TO eps_web;
