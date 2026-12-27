package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/tsutsumi389/nakamise-service-kit/authn"

	"github.com/tsutsumi389/nakamise-payment/internal/domain"
)

// Operate は、与信を取った後の決済を進める。どの操作も、代行会社の返した状態を正とする。
type Operate struct {
	Store   Store
	Gateway Gateway
}

// Sync は代行会社に照会し、最新の状態にする。
func (u Operate) Sync(ctx context.Context, id string) (*domain.Payment, error) {
	p, err := u.get(ctx, id)
	if err != nil || p.Settled() {
		return p, err
	}
	r, err := u.Gateway.Find(ctx, id)
	return u.apply(ctx, id, r, err, func(p *domain.Payment) { p.Missing(time.Now()) })
}

// Capture は売上を確定する。
func (u Operate) Capture(ctx context.Context, id string) (*domain.Payment, error) {
	p, err := u.get(ctx, id)
	if err != nil || p.Status == domain.StatusCaptured {
		return p, err
	}
	if p.Status != domain.StatusAuthorized {
		return nil, domain.ErrNotCapturable
	}
	r, err := u.Gateway.Capture(ctx, id)
	return u.apply(ctx, id, r, err, nil)
}

// Cancel は、売上を確定する前の決済を取り消す。確定が先に済んでいれば、確定した決済を返す。
func (u Operate) Cancel(ctx context.Context, id string) (*domain.Payment, error) {
	p, err := u.get(ctx, id)
	if err != nil || p.Settled() {
		return p, err
	}
	r, err := u.Gateway.Cancel(ctx, id)
	return u.apply(ctx, id, r, err, func(p *domain.Payment) { p.Missing(time.Now()) })
}

func (u Operate) get(ctx context.Context, id string) (*domain.Payment, error) {
	if err := authn.RequireKind(ctx, authn.KindService); err != nil {
		return nil, err
	}
	return u.Store.GetPayment(ctx, id)
}

func (u Operate) apply(ctx context.Context, id string, r domain.Result, err error, missing func(*domain.Payment)) (*domain.Payment, error) {
	if missing != nil && errors.Is(err, ErrNotAtGateway) {
		return apply(ctx, u.Store, id, func(p *domain.Payment) error { missing(p); return nil })
	}
	if err != nil {
		return nil, err
	}
	return apply(ctx, u.Store, id, func(p *domain.Payment) error { return p.Apply(r) })
}
