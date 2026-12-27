-- +goose Up
-- 返品による返金では返品のID、取消による返金では空。同じ理由で2回返金しない。
ALTER TABLE refunds ADD COLUMN return_id text NOT NULL DEFAULT '',
    DROP CONSTRAINT refunds_seller_order_id_key,
    ADD CONSTRAINT refunds_once UNIQUE (seller_order_id, return_id);

-- +goose Down
ALTER TABLE refunds DROP CONSTRAINT refunds_once, DROP COLUMN return_id,
    ADD CONSTRAINT refunds_seller_order_id_key UNIQUE (seller_order_id);
