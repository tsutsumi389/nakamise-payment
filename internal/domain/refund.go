package domain

import (
	"errors"
	"time"
)

var (
	ErrNotRefundable = errors.New("売上を確定していない決済は返金できません")
	ErrOverRefund    = errors.New("返金の合計が、支払われた額を超えます")
	// ErrRefused は、代行会社が返金をはっきり断ったことを表す。やり直しても通らない。
	ErrRefused = errors.New("決済代行会社が返金を断りました")
)

// RefundStatus は返金の状態。
type RefundStatus string

const (
	RefundPending   RefundStatus = "pending"
	RefundSucceeded RefundStatus = "succeeded"
	RefundFailed    RefundStatus = "failed" // 運営の対応が要る
)

const (
	firstRetry = 30 * time.Second
	maxRetry   = time.Hour
)

// RefundCause は、返金のもとになった取消か返品。同じものでは1回だけ返金する。
type RefundCause struct {
	ShopID        string
	SellerOrderID string
	ReturnID      string // 取消では空
}

// Refund は、1回の取消か返品による返金。
type Refund struct {
	ID        string
	PaymentID string
	RefundCause
	Amount    int64
	Status    RefundStatus
	CreatedAt time.Time
}

// NewRefund は返金を作る。requested は、断られたものを除く、これまでの返金の合計。
func (p *Payment) NewRefund(id string, cause RefundCause, amount, requested int64, now time.Time) (*Refund, error) {
	switch {
	case p.Status != StatusCaptured:
		return nil, ErrNotRefundable
	case amount < 1:
		return nil, ErrInvalidAmount
	case amount > p.Amount-requested:
		return nil, ErrOverRefund
	}
	return &Refund{ID: id, PaymentID: p.ID, RefundCause: cause, Amount: amount, Status: RefundPending, CreatedAt: now}, nil
}

// RetryAfter は、attempts 回目の依頼の結果が分からなかったときに、次に試すまでの間隔を返す。
func RetryAfter(attempts int) time.Duration {
	d := firstRetry
	for range attempts - 1 {
		if d *= 2; d >= maxRetry {
			return maxRetry
		}
	}
	return d
}
