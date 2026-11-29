-- +goose NO TRANSACTION
-- +goose Up
-- Step 10, part two: the orders indexes the growth features read through are built CONCURRENTLY
-- (code use counts at hold time, the roll-up's drift scan, the audience by buyer, attributed
-- orders), and the composite foreign keys from orders to promoters, codes and links are added NOT
-- VALID and then validated, so neither blocks sales writes on a large orders table. Every statement
-- can be re-run: a migration stopped half-way is finished by the next start (a failed concurrent
-- build leaves an invalid index, which the DROP removes first).
SET lock_timeout = '5s';

DROP INDEX CONCURRENTLY IF EXISTS sales.orders_code_idx;
CREATE INDEX CONCURRENTLY orders_code_idx ON sales.orders (organiser_id, code_id) WHERE code_id IS NOT NULL;
DROP INDEX CONCURRENTLY IF EXISTS sales.orders_paid_changed_idx;
CREATE INDEX CONCURRENTLY orders_paid_changed_idx ON sales.orders (updated_at) WHERE paid_at IS NOT NULL;
DROP INDEX CONCURRENTLY IF EXISTS sales.orders_audience_idx;
CREATE INDEX CONCURRENTLY orders_audience_idx ON sales.orders (organiser_id, buyer_email) WHERE buyer_email IS NOT NULL AND state IN ('paid', 'issued');

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'orders_promoter_fk' AND conrelid = 'sales.orders'::regclass) THEN
        ALTER TABLE sales.orders ADD CONSTRAINT orders_promoter_fk FOREIGN KEY (organiser_id, promoter_id)
            REFERENCES sales.promoters (organiser_id, id) NOT VALID;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'orders_code_fk' AND conrelid = 'sales.orders'::regclass) THEN
        ALTER TABLE sales.orders ADD CONSTRAINT orders_code_fk FOREIGN KEY (organiser_id, code_id)
            REFERENCES sales.promo_codes (organiser_id, id) NOT VALID;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'orders_link_fk' AND conrelid = 'sales.orders'::regclass) THEN
        ALTER TABLE sales.orders ADD CONSTRAINT orders_link_fk FOREIGN KEY (organiser_id, link_id)
            REFERENCES sales.promo_links (organiser_id, id) NOT VALID;
    END IF;
END
$$;
-- +goose StatementEnd

-- VALIDATE takes SHARE UPDATE EXCLUSIVE: reads and writes go on while it scans.
SET lock_timeout = '0';
ALTER TABLE sales.orders VALIDATE CONSTRAINT orders_promoter_fk;
ALTER TABLE sales.orders VALIDATE CONSTRAINT orders_code_fk;
ALTER TABLE sales.orders VALIDATE CONSTRAINT orders_link_fk;
ALTER TABLE sales.orders VALIDATE CONSTRAINT orders_channel_check;
ALTER TABLE sales.orders VALIDATE CONSTRAINT orders_attr_check;
ALTER TABLE sales.orders VALIDATE CONSTRAINT orders_discount_check;
ALTER TABLE sales.order_lines VALIDATE CONSTRAINT order_lines_discount_check;
RESET lock_timeout;

-- +goose Down
SELECT 1;
