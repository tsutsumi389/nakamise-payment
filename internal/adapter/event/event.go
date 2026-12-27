// Package event は、イベントを受けて返金と送金を受け付ける。
package event

import (
	"context"

	"github.com/jackc/pgx/v5"
	orderv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/order/v1"
	settlementv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/settlement/v1"
	"github.com/tsutsumi389/nakamise-service-kit/event"

	"github.com/tsutsumi389/nakamise-payment/internal/adapter/postgres"
	"github.com/tsutsumi389/nakamise-payment/internal/domain"
	"github.com/tsutsumi389/nakamise-payment/internal/usecase"
)

// Subscribe は、店舗別注文の取消、返品の完了、送金の依頼を受ける処理を登録する。
func Subscribe(s *event.Subscriber, store *postgres.Store) {
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *orderv1.SellerOrderCanceled) error {
		if e.GetRefundYen() == 0 { // すべてポイントやクーポンで支払われていた
			return nil
		}
		cause := domain.RefundCause{ShopID: m.ShopID, SellerOrderID: e.GetSellerOrderId()}
		return usecase.RequestRefund(ctx, store.WithTx(tx), e.GetPaymentId(), cause, e.GetRefundYen())
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *orderv1.ReturnCompleted) error {
		if e.GetRefundYen() == 0 { // 検品で受け入れなかったか、ポイントだけを戻す
			return nil
		}
		cause := domain.RefundCause{ShopID: m.ShopID, SellerOrderID: e.GetSellerOrderId(), ReturnID: e.GetReturnId()}
		return usecase.RequestRefund(ctx, store.WithTx(tx), e.GetPaymentId(), cause, e.GetRefundYen())
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *settlementv1.PayoutRequested) error {
		return usecase.RequestPayout(ctx, store.WithTx(tx), e.GetSettlementId(), e.GetAttempt(), m.ShopID, e.GetAmountYen())
	})
}
