-- +goose Up
CREATE TABLE payouts (
    id              uuid PRIMARY KEY,
    settlement_id   text NOT NULL,
    attempt         integer NOT NULL CHECK (attempt > 0),
    shop_id         text NOT NULL,
    amount_yen      bigint NOT NULL CHECK (amount_yen > 0),
    status          text NOT NULL CHECK (status IN ('pending', 'succeeded', 'failed')),
    attempts        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL,
    created_at      timestamptz NOT NULL,
    finished_at     timestamptz,
    -- 1つの依頼で、2回送金しない
    UNIQUE (settlement_id, attempt)
);
CREATE INDEX payouts_pending ON payouts (next_attempt_at) WHERE status = 'pending';
CREATE INDEX payouts_finished ON payouts (finished_at) WHERE status = 'succeeded';

ALTER TABLE payments ADD COLUMN captured_at timestamptz;
UPDATE payments SET captured_at = created_at WHERE status = 'captured';
CREATE INDEX payments_captured ON payments (captured_at) WHERE captured_at IS NOT NULL;
ALTER TABLE refunds ADD COLUMN finished_at timestamptz;
UPDATE refunds SET finished_at = updated_at WHERE status <> 'pending';
CREATE INDEX refunds_finished ON refunds (finished_at) WHERE status = 'succeeded';

-- 実際に動いたお金。決済代行会社の記録と突き合わせる。
CREATE VIEW movements AS
SELECT 'charge'::text AS kind, id, amount_yen, captured_at::timestamptz AS occurred_at FROM payments WHERE captured_at IS NOT NULL
UNION ALL
SELECT 'refund'::text, id, amount_yen, finished_at::timestamptz FROM refunds WHERE status = 'succeeded'
UNION ALL
SELECT 'payout'::text, id, amount_yen, finished_at::timestamptz FROM payouts WHERE status = 'succeeded';

-- +goose Down
DROP VIEW movements;
ALTER TABLE refunds DROP COLUMN finished_at;
ALTER TABLE payments DROP COLUMN captured_at;
DROP TABLE payouts;
