package usecase

import (
	"context"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"github.com/tsutsumi389/nakamise-payment/internal/domain"
)

// RequestPayout は、出店者への送金を受け付ける。同じ締めと番号では1回だけ受け付ける。
// 代行会社への依頼は Payout が行う。
func RequestPayout(ctx context.Context, tx Tx, settlementID string, attempt int32, shopID string, amount int64) error {
	p, err := domain.NewPayout(uuid.NewV7().String(), settlementID, attempt, shopID, amount, time.Now())
	if err != nil {
		return err
	}
	return tx.InsertPayout(ctx, p)
}

// Payout は、受け付けた送金を代行会社に依頼し続ける。複数台で動かしてもよい。
type Payout struct {
	Store   Store
	Gateway Gateway
	Log     *slog.Logger
}

// Run は ctx が終わるまで動く。結果が分からない送金は、間隔を空けて同じIDでやり直す。
func (u Payout) Run(ctx context.Context) error {
	return work(ctx, u.Log, "送金できませんでした。後でやり直します", u.one)
}

func (u Payout) one(ctx context.Context) (bool, error) {
	p, found, err := u.Store.ClaimPayout(ctx, time.Now())
	if err != nil || !found {
		return false, err
	}
	switch err := u.Gateway.Payout(ctx, p.ID, p.ShopID, p.Amount); {
	case err == nil:
		p.Status = domain.PayoutSucceeded
	case errors.Is(err, domain.ErrRefused):
		p.Status = domain.PayoutFailed
		u.Log.ErrorContext(ctx, "送金が断られました。運営の対応が要ります", "payout_id", p.ID, "settlement_id", p.SettlementID)
	default:
		return true, err
	}
	return true, u.Store.InTx(ctx, func(tx Tx) error { return tx.FinishPayout(ctx, p) })
}
