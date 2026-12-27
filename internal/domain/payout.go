package domain

import (
	"errors"
	"time"
)

var ErrInvalidPayout = errors.New("送金の依頼が正しくありません")

// PayoutStatus は送金の状態。
type PayoutStatus string

const (
	PayoutPending   PayoutStatus = "pending"
	PayoutSucceeded PayoutStatus = "succeeded"
	PayoutFailed    PayoutStatus = "failed" // 運営がやり直すと、次の番号の送金になる
)

// Payout は、出店者への1回の送金。額は settlement が決める。
type Payout struct {
	ID           string
	SettlementID string
	Attempt      int32 // 同じ締めと番号では、1回だけ送金する
	ShopID       string
	Amount       int64
	Status       PayoutStatus
	CreatedAt    time.Time
}

func NewPayout(id, settlementID string, attempt int32, shopID string, amount int64, now time.Time) (*Payout, error) {
	if settlementID == "" || attempt < 1 || shopID == "" || amount < 1 {
		return nil, ErrInvalidPayout
	}
	return &Payout{ID: id, SettlementID: settlementID, Attempt: attempt, ShopID: shopID, Amount: amount, Status: PayoutPending, CreatedAt: now}, nil
}
