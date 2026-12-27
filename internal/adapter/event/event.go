// Package event は、order のイベントを受けて返金を受け付ける。
package event

import (
	"context"

	"github.com/jackc/pgx/v5"
	orderv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/order/v1"
	"github.com/tsutsumi389/nakamise-service-kit/event"

	"github.com/tsutsumi389/nakamise-payment/internal/adapter/postgres"
	"github.com/tsutsumi389/nakamise-payment/internal/usecase"
)

// Subscribe は、店舗別注文の取消を受ける処理を登録する。
func Subscribe(s *event.Subscriber, store *postgres.Store) {
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *orderv1.SellerOrderCanceled) error {
		return usecase.RequestRefund(ctx, store.WithTx(tx), e.GetPaymentId(), m.ShopID, e.GetSellerOrderId(), e.GetRefundYen())
	})
}
