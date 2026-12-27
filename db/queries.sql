-- name: InsertPayment :execrows
INSERT INTO payments (id, order_id, idempotency_key, status, amount_yen, created_at) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (idempotency_key) DO NOTHING;

-- name: GetPaymentByKey :one
SELECT * FROM payments WHERE idempotency_key = $1;

-- name: GetPayment :one
SELECT * FROM payments WHERE id = $1;

-- name: LockPayment :one
SELECT * FROM payments WHERE id = $1 FOR UPDATE;

-- name: SavePayment :exec
UPDATE payments SET status = $2, refunded_yen = $3, failure_reason = $4, action_url = $5, updated_at = now() WHERE id = $1;

-- name: ListRefunds :many
SELECT * FROM refunds WHERE payment_id = $1 ORDER BY id;

-- name: SumRefunds :one
SELECT coalesce(sum(amount_yen), 0)::bigint FROM refunds WHERE payment_id = $1 AND status <> 'failed';

-- name: HasRefund :one
SELECT EXISTS (SELECT FROM refunds WHERE seller_order_id = $1 AND return_id = $2);

-- name: InsertRefund :exec
INSERT INTO refunds (id, payment_id, shop_id, seller_order_id, return_id, amount_yen, status, next_attempt_at, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8);

-- name: LockDueRefund :one
SELECT * FROM refunds WHERE status = 'pending' AND next_attempt_at <= $1
ORDER BY next_attempt_at LIMIT 1 FOR UPDATE SKIP LOCKED;

-- name: ScheduleRefund :exec
UPDATE refunds SET attempts = $2, next_attempt_at = $3, updated_at = now() WHERE id = $1;

-- name: FinishRefund :execrows
UPDATE refunds SET status = $2, updated_at = now() WHERE id = $1 AND status = 'pending';
