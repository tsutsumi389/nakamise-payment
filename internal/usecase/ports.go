// Package usecase は、APIから呼ばれる操作と定期処理を1ファイルに1つずつ持つ。
package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/tsutsumi389/nakamise-payment/internal/domain"
)

// ErrNotAtGateway は、代行会社にその決済の記録がないことを表す。
var ErrNotAtGateway = errors.New("決済代行会社に記録がありません")

// Gateway は決済代行会社。どの操作も、同じIDで何度呼んでも1回だけ行われる。
// 結果が分からないときは domain.ErrUnavailable を返す。
type Gateway interface {
	Authorize(ctx context.Context, in GatewayPayment) (domain.Result, error)
	Find(ctx context.Context, paymentID string) (domain.Result, error)
	Capture(ctx context.Context, paymentID string) (domain.Result, error)
	Cancel(ctx context.Context, paymentID string) (domain.Result, error)
	// Refund は、はっきり断られたら domain.ErrRefused を返す。
	Refund(ctx context.Context, refundID, paymentID string, amount int64) error
	// Payout は店舗へ送金する。振込先は、店舗のIDで代行会社に登録してある。断られたら domain.ErrRefused を返す。
	Payout(ctx context.Context, payoutID, shopID string, amount int64) error
	// Movements は、from 以上、to 未満に動いたお金を返す。
	Movements(ctx context.Context, from, to time.Time) ([]domain.Movement, error)
}

// GatewayPayment は与信の依頼。
type GatewayPayment struct {
	PaymentID string
	Amount    int64
	Token     string
	ReturnURL string
}

// Store は決済の保存先。実装は adapter/postgres にある。
type Store interface {
	InTx(ctx context.Context, fn func(Tx) error) error
	// GetPayment は、なければ domain.ErrPaymentNotFound を返す。
	GetPayment(ctx context.Context, id string) (*domain.Payment, error)
	ListRefunds(ctx context.Context, paymentID string) ([]domain.Refund, error)
	// ClaimRefund は、試す時刻が来た返金を1件取り、次に試す時刻まで他の処理に渡さない。
	ClaimRefund(ctx context.Context, now time.Time) (r *domain.Refund, found bool, err error)
	// ClaimPayout は、送金について ClaimRefund と同じことをする。
	ClaimPayout(ctx context.Context, now time.Time) (p *domain.Payout, found bool, err error)
	// ListMovements は、from 以上、to 未満に動いたお金と、ids の動きを返す。
	ListMovements(ctx context.Context, from, to time.Time, ids []string) ([]domain.Movement, error)
}

// Tx はトランザクションの中でできること。
type Tx interface {
	// InsertPayment は、同じ鍵の決済がすでにあれば、それを返す。
	InsertPayment(ctx context.Context, p *domain.Payment) (existing *domain.Payment, err error)
	LockPayment(ctx context.Context, id string) (*domain.Payment, error)
	SavePayment(ctx context.Context, p *domain.Payment) error

	// RequestedRefunds は、断られたものを除く返金の合計を返す。
	RequestedRefunds(ctx context.Context, paymentID string) (int64, error)
	// HasRefund は、その取消か返品の返金をすでに受け付けたかを返す。
	HasRefund(ctx context.Context, cause domain.RefundCause) (bool, error)
	InsertRefund(ctx context.Context, r *domain.Refund) error
	// FinishRefund は返金の結果を保存し、イベントを送信予定に加える。すでに終わっていれば false を返す。
	FinishRefund(ctx context.Context, r *domain.Refund, p *domain.Payment) (bool, error)

	// InsertPayout は、同じ締めと番号の送金がすでにあれば何もしない。
	InsertPayout(ctx context.Context, p *domain.Payout) error
	// FinishPayout は送金の結果を保存し、イベントを送信予定に加える。すでに終わっていれば何もしない。
	FinishPayout(ctx context.Context, p *domain.Payout) error
}
