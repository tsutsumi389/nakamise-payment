// server は payment を起動する。
package main

import (
	"net/http"

	"connectrpc.com/connect"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/payment/v1/paymentv1connect"
	"github.com/tsutsumi389/nakamise-service-kit/app"
	"github.com/tsutsumi389/nakamise-service-kit/config"
	kitevent "github.com/tsutsumi389/nakamise-service-kit/event"

	"github.com/tsutsumi389/nakamise-payment/db"
	"github.com/tsutsumi389/nakamise-payment/internal/adapter/event"
	"github.com/tsutsumi389/nakamise-payment/internal/adapter/postgres"
	"github.com/tsutsumi389/nakamise-payment/internal/adapter/rpc"
	"github.com/tsutsumi389/nakamise-payment/internal/adapter/testpay"
	"github.com/tsutsumi389/nakamise-payment/internal/usecase"
)

func main() {
	app.Main("payment", db.Migrations(), func(a *app.App) error {
		url, err := config.Require("TESTPAY_URL")
		if err != nil {
			return err
		}
		return setup(a, testpay.NewGateway(url, testpay.DefaultTimeout))
	})
}

// setup はAPI、イベントの処理、定期処理を組み立てる。
func setup(a *app.App, gateway usecase.Gateway) error {
	store := postgres.NewStore(a.DB, kitevent.NewOutbox(a.Name))
	h := &rpc.Handler{
		Authorize: usecase.Authorize{Store: store, Gateway: gateway},
		Operate:   usecase.Operate{Store: store, Gateway: gateway},
		Get:       usecase.Get{Store: store},
		Movements: usecase.Movements{Store: store, Gateway: gateway},
	}
	a.Server.Handle(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return paymentv1connect.NewPaymentServiceHandler(h, opts...)
	})
	sub := kitevent.NewSubscriber(a.Name, a.DB, a.JS, a.Log)
	event.Subscribe(sub, store)
	a.Go(sub.Run)
	a.Go(usecase.Refund{Store: store, Gateway: gateway, Log: a.Log}.Run)
	a.Go(usecase.Payout{Store: store, Gateway: gateway, Log: a.Log}.Run)
	return nil
}
