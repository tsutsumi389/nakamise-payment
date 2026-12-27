// Package postgres は決済と返金を PostgreSQL に保存する。
package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	paymentv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/payment/v1"
	"github.com/tsutsumi389/nakamise-service-kit/event"
	kitpg "github.com/tsutsumi389/nakamise-service-kit/postgres"
	"google.golang.org/protobuf/proto"

	"github.com/tsutsumi389/nakamise-payment/internal/adapter/postgres/sqlcgen"
	"github.com/tsutsumi389/nakamise-payment/internal/domain"
	"github.com/tsutsumi389/nakamise-payment/internal/usecase"
)

// Store は usecase.Store の実装。
type Store struct {
	pool   *pgxpool.Pool
	outbox *event.Outbox
}

func NewStore(pool *pgxpool.Pool, outbox *event.Outbox) *Store {
	return &Store{pool: pool, outbox: outbox}
}

func (s *Store) InTx(ctx context.Context, fn func(usecase.Tx) error) error {
	return kitpg.InTx(ctx, s.pool, func(tx pgx.Tx) error { return fn(s.WithTx(tx)) })
}

// WithTx は、すでに始まっているトランザクションの中で使う usecase.Tx を返す。
func (s *Store) WithTx(tx pgx.Tx) usecase.Tx {
	return &txStore{tx: tx, q: sqlcgen.New(tx), outbox: s.outbox}
}

func (s *Store) GetPayment(ctx context.Context, id string) (*domain.Payment, error) {
	return payment(sqlcgen.New(s.pool).GetPayment(ctx, id))
}

func (s *Store) ListRefunds(ctx context.Context, paymentID string) ([]domain.Refund, error) {
	rows, err := sqlcgen.New(s.pool).ListRefunds(ctx, paymentID)
	if err != nil {
		return nil, err
	}
	res := make([]domain.Refund, len(rows))
	for i, r := range rows {
		res[i] = *toRefund(r)
	}
	return res, nil
}

func (s *Store) ClaimRefund(ctx context.Context, now time.Time) (r *domain.Refund, found bool, err error) {
	err = kitpg.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		row, err := q.LockDueRefund(ctx, now)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		r, found = toRefund(row), true
		n := row.Attempts + 1
		return q.ScheduleRefund(ctx, sqlcgen.ScheduleRefundParams{ID: row.ID, Attempts: n, NextAttemptAt: now.Add(domain.RetryAfter(int(n)))})
	})
	return r, found, err
}

func (s *Store) ClaimPayout(ctx context.Context, now time.Time) (p *domain.Payout, found bool, err error) {
	err = kitpg.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		r, err := q.LockDuePayout(ctx, now)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		p, found = &domain.Payout{
			ID: r.ID, SettlementID: r.SettlementID, Attempt: r.Attempt, ShopID: r.ShopID, Amount: r.AmountYen,
			Status: domain.PayoutStatus(r.Status), CreatedAt: r.CreatedAt,
		}, true
		n := r.Attempts + 1
		return q.SchedulePayout(ctx, sqlcgen.SchedulePayoutParams{ID: r.ID, Attempts: n, NextAttemptAt: now.Add(domain.RetryAfter(int(n)))})
	})
	return p, found, err
}

func (s *Store) ListMovements(ctx context.Context, from, to time.Time, ids []string) ([]domain.Movement, error) {
	rows, err := sqlcgen.New(s.pool).ListMovements(ctx, sqlcgen.ListMovementsParams{Since: from, Until: to, Ids: ids})
	if err != nil {
		return nil, err
	}
	res := make([]domain.Movement, len(rows))
	for i, r := range rows {
		res[i] = domain.Movement{Kind: domain.MovementKind(r.Kind), ID: r.ID, Amount: r.AmountYen, At: r.OccurredAt}
	}
	return res, nil
}

type txStore struct {
	tx     pgx.Tx
	q      *sqlcgen.Queries
	outbox *event.Outbox
}

func (t *txStore) InsertPayment(ctx context.Context, p *domain.Payment) (*domain.Payment, error) {
	n, err := t.q.InsertPayment(ctx, sqlcgen.InsertPaymentParams{
		ID: p.ID, OrderID: p.OrderID, IdempotencyKey: p.Key, Status: string(p.Status), AmountYen: p.Amount, CreatedAt: p.CreatedAt,
	})
	if err != nil || n == 1 {
		return nil, err
	}
	return payment(t.q.GetPaymentByKey(ctx, p.Key))
}

func (t *txStore) LockPayment(ctx context.Context, id string) (*domain.Payment, error) {
	return payment(t.q.LockPayment(ctx, id))
}

func (t *txStore) SavePayment(ctx context.Context, p *domain.Payment) error {
	return t.q.SavePayment(ctx, sqlcgen.SavePaymentParams{
		ID: p.ID, Status: string(p.Status), RefundedYen: p.Refunded, FailureReason: string(p.Reason), ActionUrl: p.ActionURL,
	})
}

func (t *txStore) RequestedRefunds(ctx context.Context, paymentID string) (int64, error) {
	return t.q.SumRefunds(ctx, paymentID)
}

func (t *txStore) HasRefund(ctx context.Context, c domain.RefundCause) (bool, error) {
	return t.q.HasRefund(ctx, sqlcgen.HasRefundParams{SellerOrderID: c.SellerOrderID, ReturnID: c.ReturnID})
}

func (t *txStore) InsertRefund(ctx context.Context, r *domain.Refund) error {
	return t.q.InsertRefund(ctx, sqlcgen.InsertRefundParams{
		ID: r.ID, PaymentID: r.PaymentID, ShopID: r.ShopID, SellerOrderID: r.SellerOrderID, ReturnID: r.ReturnID, AmountYen: r.Amount,
		Status: string(r.Status), NextAttemptAt: r.CreatedAt,
	})
}

func (t *txStore) FinishRefund(ctx context.Context, r *domain.Refund, p *domain.Payment) (bool, error) {
	n, err := t.q.FinishRefund(ctx, sqlcgen.FinishRefundParams{ID: r.ID, Status: string(r.Status)})
	if err != nil || n == 0 {
		return false, err
	}
	var e proto.Message = &paymentv1.PaymentRefunded{
		PaymentId: p.ID, OrderId: p.OrderID, SellerOrderId: r.SellerOrderID, ReturnId: r.ReturnID, RefundId: r.ID, AmountYen: r.Amount,
	}
	if r.Status == domain.RefundFailed {
		e = &paymentv1.RefundFailed{PaymentId: p.ID, OrderId: p.OrderID, SellerOrderId: r.SellerOrderID, RefundId: r.ID, AmountYen: r.Amount}
	}
	return true, t.outbox.Add(ctx, t.tx, r.ShopID, time.Now(), e)
}

func (t *txStore) InsertPayout(ctx context.Context, p *domain.Payout) error {
	return t.q.InsertPayout(ctx, sqlcgen.InsertPayoutParams{
		ID: p.ID, SettlementID: p.SettlementID, Attempt: p.Attempt, ShopID: p.ShopID, AmountYen: p.Amount, Status: string(p.Status), NextAttemptAt: p.CreatedAt,
	})
}

func (t *txStore) FinishPayout(ctx context.Context, p *domain.Payout) error {
	n, err := t.q.FinishPayout(ctx, sqlcgen.FinishPayoutParams{ID: p.ID, Status: string(p.Status)})
	if err != nil || n == 0 {
		return err
	}
	var e proto.Message = &paymentv1.PayoutSucceeded{PayoutId: p.ID, SettlementId: p.SettlementID, Attempt: p.Attempt, AmountYen: p.Amount}
	if p.Status == domain.PayoutFailed {
		e = &paymentv1.PayoutFailed{PayoutId: p.ID, SettlementId: p.SettlementID, Attempt: p.Attempt, AmountYen: p.Amount}
	}
	return t.outbox.Add(ctx, t.tx, p.ShopID, time.Now(), e)
}

func payment(r sqlcgen.Payment, err error) (*domain.Payment, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrPaymentNotFound
	}
	if err != nil {
		return nil, err
	}
	return &domain.Payment{
		ID: r.ID, OrderID: r.OrderID, Key: r.IdempotencyKey, Status: domain.Status(r.Status), Amount: r.AmountYen, Refunded: r.RefundedYen,
		Reason: domain.FailureReason(r.FailureReason), ActionURL: r.ActionUrl, CreatedAt: r.CreatedAt,
	}, nil
}

func toRefund(r sqlcgen.Refund) *domain.Refund {
	return &domain.Refund{
		ID: r.ID, PaymentID: r.PaymentID, Amount: r.AmountYen,
		RefundCause: domain.RefundCause{ShopID: r.ShopID, SellerOrderID: r.SellerOrderID, ReturnID: r.ReturnID},
		Status:      domain.RefundStatus(r.Status), CreatedAt: r.CreatedAt,
	}
}
