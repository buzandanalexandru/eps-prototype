-- +goose NO TRANSACTION
-- +goose Up
-- Step 9, part two (review 21 and 30): the orders index on ticket_id is built CONCURRENTLY, and
-- the composite foreign keys from orders to tickets and listings are added NOT VALID and then
-- validated, so neither blocks sales writes on a large orders table. Goose runs this file outside
-- a transaction, statement by statement on one connection; every statement can be re-run, so a
-- migration stopped half-way is finished by the next start (a failed concurrent build leaves an
-- invalid index, which the DROP removes first).
SET lock_timeout = '5s';

DROP INDEX CONCURRENTLY IF EXISTS sales.orders_ticket_idx;
CREATE INDEX CONCURRENTLY orders_ticket_idx ON sales.orders (organiser_id, ticket_id) WHERE ticket_id IS NOT NULL;
DROP INDEX CONCURRENTLY IF EXISTS sales.orders_listing_idx;
CREATE INDEX CONCURRENTLY orders_listing_idx ON sales.orders (organiser_id, listing_id) WHERE listing_id IS NOT NULL;

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'orders_ticket_fk' AND conrelid = 'sales.orders'::regclass) THEN
        ALTER TABLE sales.orders ADD CONSTRAINT orders_ticket_fk FOREIGN KEY (organiser_id, ticket_id)
            REFERENCES sales.tickets (organiser_id, id) NOT VALID;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'orders_listing_fk' AND conrelid = 'sales.orders'::regclass) THEN
        ALTER TABLE sales.orders ADD CONSTRAINT orders_listing_fk FOREIGN KEY (organiser_id, listing_id)
            REFERENCES sales.resale_listings (organiser_id, id) NOT VALID;
    END IF;
END
$$;
-- +goose StatementEnd

-- VALIDATE takes SHARE UPDATE EXCLUSIVE: reads and writes go on while it scans.
SET lock_timeout = '0';
ALTER TABLE sales.orders VALIDATE CONSTRAINT orders_ticket_fk;
ALTER TABLE sales.orders VALIDATE CONSTRAINT orders_listing_fk;
ALTER TABLE sales.orders VALIDATE CONSTRAINT orders_kind_check;
ALTER TABLE sales.orders VALIDATE CONSTRAINT orders_kind_ticket_check;
ALTER TABLE sales.orders VALIDATE CONSTRAINT orders_kind_listing_check;
RESET lock_timeout;

-- +goose Down
SELECT 1;
