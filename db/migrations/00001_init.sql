-- +goose Up
CREATE TABLE payments (
    id              uuid PRIMARY KEY,
    order_id        text NOT NULL,
    idempotency_key text NOT NULL UNIQUE,
    status          text NOT NULL CHECK (status IN ('processing', 'requires_action', 'authorized', 'captured', 'canceled', 'failed')),
    amount_yen      bigint NOT NULL CHECK (amount_yen > 0),
    -- 業務ルールの誤りがあっても、払いすぎをDBで止める
    refunded_yen    bigint NOT NULL DEFAULT 0 CHECK (refunded_yen BETWEEN 0 AND amount_yen),
    failure_reason  text NOT NULL DEFAULT '',
    action_url      text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX payments_order ON payments (order_id);

CREATE TABLE refunds (
    id              uuid PRIMARY KEY,
    payment_id      uuid NOT NULL REFERENCES payments,
    shop_id         text NOT NULL,
    -- 1つの店舗別注文で、2回返金しない
    seller_order_id text NOT NULL UNIQUE,
    amount_yen      bigint NOT NULL CHECK (amount_yen > 0),
    status          text NOT NULL CHECK (status IN ('pending', 'succeeded', 'failed')),
    attempts        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL,
    created_at      timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX refunds_payment ON refunds (payment_id);
CREATE INDEX refunds_pending ON refunds (next_attempt_at) WHERE status = 'pending';

-- +goose Down
DROP TABLE refunds, payments;
