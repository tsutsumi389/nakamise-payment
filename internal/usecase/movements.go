package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/tsutsumi389/nakamise-service-kit/authn"

	"github.com/tsutsumi389/nakamise-payment/internal/domain"
)

const (
	maxMovementPeriod = 31 * 24 * time.Hour
	// clockGap は、代行会社とこちらの記録の時刻がずれてもよい長さ。
	clockGap = time.Hour
)

var ErrInvalidPeriod = errors.New("期間は31日までで、始まりを終わりより前にしてください")

// Movements は、動いたお金を代行会社の記録と突き合わせる。
type Movements struct {
	Store   Store
	Gateway Gateway
}

func (u Movements) Do(ctx context.Context, from, to time.Time) ([]domain.Match, error) {
	if err := authn.RequireKind(ctx, authn.KindService); err != nil {
		return nil, err
	}
	if !from.Before(to) || to.Sub(from) > maxMovementPeriod {
		return nil, ErrInvalidPeriod
	}
	theirs, err := u.Gateway.Movements(ctx, from.Add(-clockGap), to.Add(clockGap))
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(theirs))
	for i, m := range theirs {
		ids[i] = m.ID
	}
	ours, err := u.Store.ListMovements(ctx, from, to, ids)
	if err != nil {
		return nil, err
	}
	return domain.MatchMovements(ours, theirs, from, to), nil
}
