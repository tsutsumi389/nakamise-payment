// Package domain は、決済と返金のルールを持つ。DBや通信には依存しない。
package domain

import (
	"errors"
	"fmt"
	"time"
)

var (
	ErrInvalidOrder    = errors.New("注文のIDが必要です")
	ErrInvalidAmount   = errors.New("金額は1円以上です")
	ErrPaymentNotFound = errors.New("決済が見つかりません")
	ErrNotCapturable   = errors.New("与信が済んでいない決済は、売上を確定できません")
	ErrKeyReused       = errors.New("同じ idempotency_key が別の内容で使われています")
	// ErrUnavailable は、決済代行会社の結果が分からないことを表す。失敗とは扱わない。
	ErrUnavailable = errors.New("決済代行会社の結果を確認できません。時間をおいてやり直してください")
)

// Status は決済の状態。
type Status string

const (
	StatusProcessing     Status = "processing"      // 結果が分からない
	StatusRequiresAction Status = "requires_action" // 本人認証を待っている
	StatusAuthorized     Status = "authorized"
	StatusCaptured       Status = "captured"
	StatusCanceled       Status = "canceled"
	StatusFailed         Status = "failed"
)

// order は状態の進む順番。遅れて届いた古い結果で、状態を戻さないために使う。
var order = map[Status]int{
	StatusProcessing: 0, StatusRequiresAction: 1, StatusAuthorized: 2, StatusCaptured: 3, StatusCanceled: 3, StatusFailed: 3,
}

// FailureReason は失敗の分類。
type FailureReason string

const (
	ReasonDeclined             FailureReason = "declined"
	ReasonAuthenticationFailed FailureReason = "authentication_failed"
	ReasonExpired              FailureReason = "expired"
)

// lostAfter を過ぎても代行会社に記録がなければ、依頼は届かなかったとみなす。
const lostAfter = time.Minute

// Payment は1つの注文の決済。
type Payment struct {
	ID        string
	OrderID   string
	Key       string
	Status    Status
	Amount    int64
	Refunded  int64
	Reason    FailureReason
	ActionURL string
	CreatedAt time.Time
}

// Result は、決済代行会社が持つ決済の状態。
type Result struct {
	Status    Status
	Reason    FailureReason
	ActionURL string
}

// NewPayment は、結果がまだ分からない決済を作る。代行会社に依頼する前に保存する。
func NewPayment(id, orderID, key string, amount int64, now time.Time) (*Payment, error) {
	switch {
	case orderID == "":
		return nil, ErrInvalidOrder
	case amount < 1:
		return nil, ErrInvalidAmount
	}
	return &Payment{ID: id, OrderID: orderID, Key: key, Status: StatusProcessing, Amount: amount, CreatedAt: now}, nil
}

// SameRequest は、同じ内容の依頼かを返す。
func (p *Payment) SameRequest(o *Payment) bool { return p.OrderID == o.OrderID && p.Amount == o.Amount }

// Settled は、これ以上変わらない状態かを返す。
func (p *Payment) Settled() bool { return order[p.Status] == order[StatusCaptured] }

// Apply は、代行会社の状態に合わせる。後戻りする結果は無視する。
// 終わった決済が別の結果に変わっていたら、人が調べるべき食い違いとしてエラーにする。
func (p *Payment) Apply(r Result) error {
	switch {
	case p.Settled() && order[r.Status] == order[p.Status] && r.Status != p.Status:
		return fmt.Errorf("決済 %s は %s ですが、代行会社では %s です", p.ID, p.Status, r.Status)
	case order[r.Status] < order[p.Status] || p.Settled():
		return nil
	}
	p.Status, p.Reason, p.ActionURL = r.Status, r.Reason, r.ActionURL
	return nil
}

// Missing は、代行会社に記録がなかったときに、依頼から十分な時間が過ぎていれば失敗にする。
func (p *Payment) Missing(now time.Time) {
	if !p.Settled() && now.Sub(p.CreatedAt) > lostAfter {
		p.Status, p.Reason, p.ActionURL = StatusFailed, ReasonExpired, ""
	}
}
