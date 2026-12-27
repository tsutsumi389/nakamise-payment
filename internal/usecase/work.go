package usecase

import (
	"context"
	"log/slog"
	"time"
)

const workInterval = time.Second

// work は、ctx が終わるまで one を呼び続ける。one は、処理するものがあったかを返す。
func work(ctx context.Context, log *slog.Logger, failed string, one func(context.Context) (bool, error)) error {
	for {
		found, err := one(ctx)
		if err != nil && ctx.Err() == nil {
			log.ErrorContext(ctx, failed, "error", err)
		}
		if found && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(workInterval):
		}
	}
}
