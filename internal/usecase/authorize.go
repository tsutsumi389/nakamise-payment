package usecase

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/tsutsumi389/nakamise-service-kit/authn"

	"github.com/tsutsumi389/nakamise-payment/internal/domain"
)

var (
	ErrInvalidKey   = errors.New("idempotency_key は1から100文字です")
	ErrInvalidToken = errors.New("payment_method_token と return_url が必要です")
)

// Authorize は与信を取る。
type Authorize struct {
	Store   Store
	Gateway Gateway
}

type AuthorizeInput struct {
	OrderID   string
	Amount    int64
	Token     string
	ReturnURL string
	Key       string
}

// Do は、依頼の前に決済を保存する。途中で止まっても、保存した決済から結果を照会できる。
func (u Authorize) Do(ctx context.Context, in AuthorizeInput) (*domain.Payment, error) {
	if err := authn.RequireKind(ctx, authn.KindService); err != nil {
		return nil, err
	}
	if n := utf8.RuneCountInString(in.Key); n < 1 || n > 100 {
		return nil, ErrInvalidKey
	}
	if in.Token == "" || in.ReturnURL == "" {
		return nil, ErrInvalidToken
	}
	p, err := domain.NewPayment(uuid.NewV7().String(), in.OrderID, in.Key, in.Amount, time.Now())
	if err != nil {
		return nil, err
	}
	var existing *domain.Payment
	if err := u.Store.InTx(ctx, func(tx Tx) (err error) {
		existing, err = tx.InsertPayment(ctx, p)
		return err
	}); err != nil {
		return nil, err
	}
	if existing != nil {
		if !existing.SameRequest(p) {
			return nil, domain.ErrKeyReused
		}
		return existing, nil
	}
	r, err := u.Gateway.Authorize(ctx, GatewayPayment{PaymentID: p.ID, Amount: p.Amount, Token: in.Token, ReturnURL: in.ReturnURL})
	if errors.Is(err, domain.ErrUnavailable) {
		return p, nil // 結果が分からない決済として返し、後で照会してもらう
	}
	if err != nil {
		return nil, err
	}
	return apply(ctx, u.Store, p.ID, func(p *domain.Payment) error { return p.Apply(r) })
}

// apply は、代行会社の結果を決済に反映する。
// 呼び出し元が待つのをやめていても、受け取った結果は必ず保存する。
func apply(ctx context.Context, s Store, id string, change func(*domain.Payment) error) (p *domain.Payment, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err = s.InTx(ctx, func(tx Tx) error {
		if p, err = tx.LockPayment(ctx, id); err != nil {
			return err
		}
		if err := change(p); err != nil {
			return err
		}
		return tx.SavePayment(ctx, p)
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}
