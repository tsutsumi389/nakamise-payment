package usecase

import (
	"context"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"github.com/tsutsumi389/nakamise-payment/internal/domain"
)

const refundInterval = time.Second

// RequestRefund は、取り消された店舗別注文の返金を受け付ける。同じ店舗別注文では1回だけ受け付ける。
// 代行会社への依頼は Refund が行う。
func RequestRefund(ctx context.Context, tx Tx, paymentID, shopID, sellerOrderID string, amount int64) error {
	p, err := tx.LockPayment(ctx, paymentID)
	if err != nil {
		return err
	}
	done, err := tx.HasRefund(ctx, sellerOrderID)
	if err != nil || done {
		return err
	}
	requested, err := tx.RequestedRefunds(ctx, paymentID)
	if err != nil {
		return err
	}
	r, err := p.NewRefund(uuid.NewV7().String(), shopID, sellerOrderID, amount, requested, time.Now())
	if err != nil {
		return err
	}
	return tx.InsertRefund(ctx, r)
}

// Refund は、受け付けた返金を代行会社に依頼し続ける。複数台で動かしてもよい。
type Refund struct {
	Store   Store
	Gateway Gateway
	Log     *slog.Logger
}

// Run は ctx が終わるまで動く。結果が分からない返金は、間隔を空けてやり直す。
func (u Refund) Run(ctx context.Context) error {
	for {
		found, err := u.one(ctx)
		if err != nil && ctx.Err() == nil {
			u.Log.ErrorContext(ctx, "返金できませんでした。後でやり直します", "error", err)
		}
		if found && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(refundInterval):
		}
	}
}

func (u Refund) one(ctx context.Context) (bool, error) {
	r, found, err := u.Store.ClaimRefund(ctx, time.Now())
	if err != nil || !found {
		return false, err
	}
	switch err := u.Gateway.Refund(ctx, r.ID, r.PaymentID, r.Amount); {
	case err == nil:
		r.Status = domain.RefundSucceeded
	case errors.Is(err, domain.ErrRefused):
		r.Status = domain.RefundFailed
		u.Log.ErrorContext(ctx, "返金が断られました。運営の対応が要ります", "refund_id", r.ID, "payment_id", r.PaymentID)
	default:
		return true, err
	}
	return true, u.Store.InTx(ctx, func(tx Tx) error {
		p, err := tx.LockPayment(ctx, r.PaymentID)
		if err != nil {
			return err
		}
		finished, err := tx.FinishRefund(ctx, r, p)
		if err != nil || !finished || r.Status != domain.RefundSucceeded {
			return err
		}
		p.Refunded += r.Amount
		return tx.SavePayment(ctx, p)
	})
}
