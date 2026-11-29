-- Resale policy and upgrade paths per event (step 9; F6, C7): the organiser's settings, compiled
-- into the sale snapshot at publish (rules.resale, rules.upgrades), so a live sale keeps the
-- published values until the next publish. Resale starts off for every event. Upgrade paths are a
-- short list per event (at most 20, checked by the app against the event's products at publish).
-- New columns with constant defaults only: a quick catalogue-only change.

-- +goose Up
SET LOCAL lock_timeout = '5s';
ALTER TABLE control.events
    ADD COLUMN resale_enabled boolean NOT NULL DEFAULT false,
    ADD COLUMN resale_opens_at timestamptz,
    ADD COLUMN resale_close_minutes int NOT NULL DEFAULT 120 CHECK (resale_close_minutes BETWEEN 60 AND 10080),
    ADD COLUMN resale_fee_minor bigint NOT NULL DEFAULT 0 CHECK (resale_fee_minor BETWEEN 0 AND 100000000),
    ADD COLUMN upgrade_paths jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(upgrade_paths) = 'array' AND jsonb_array_length(upgrade_paths) <= 20);
