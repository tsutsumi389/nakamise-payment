package usecase

import (
	"context"

	"github.com/tsutsumi389/nakamise-service-kit/authn"

	"github.com/tsutsumi389/nakamise-payment/internal/domain"
)

// Get は決済と返金を返す。
type Get struct{ Store Store }

func (u Get) Do(ctx context.Context, id string) (*domain.Payment, []domain.Refund, error) {
	if authn.RequireService(ctx, "order") != nil {
		if err := authn.RequireStaffRole(ctx, "accountant", "support", "admin"); err != nil {
			return nil, nil, err
		}
	}
	p, err := u.Store.GetPayment(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	refunds, err := u.Store.ListRefunds(ctx, id)
	return p, refunds, err
}
