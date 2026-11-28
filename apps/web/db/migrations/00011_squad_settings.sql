-- Squad buy settings per event (step 8, F1): the organiser's switch and squad window, compiled
-- into the sale snapshot at publish (rules.squad), so a live sale keeps the published values until
-- the next publish. Events that exist now start with squad buy off; events created from now on
-- start with it on (proposal: on for new sales, off for sales already published). Two new columns
-- with constant defaults: a quick catalogue-only change.

-- +goose Up
SET LOCAL lock_timeout = '5s';
ALTER TABLE control.events
    ADD COLUMN squad_enabled boolean NOT NULL DEFAULT false,
    ADD COLUMN squad_window_minutes int NOT NULL DEFAULT 30 CHECK (squad_window_minutes BETWEEN 10 AND 2880);
ALTER TABLE control.events ALTER COLUMN squad_enabled SET DEFAULT true;
