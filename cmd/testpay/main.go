// testpay は、手元で試すための決済代行会社の代わりを起動する。本番では使わない。
//
// 使う環境変数: PUBLIC_URL（必須）、STATE_FILE、PORT（既定は 8080）。
package main

import (
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/tsutsumi389/nakamise-service-kit/config"

	"github.com/tsutsumi389/nakamise-payment/internal/testpay"
)

func main() {
	if err := run(); err != nil {
		slog.Error("testpay を終了します", "error", err)
		os.Exit(1)
	}
}

func run() error {
	public, err := config.Require("PUBLIC_URL")
	if err != nil {
		return err
	}
	h, err := (&testpay.Server{PublicURL: public, StateFile: os.Getenv("STATE_FILE"), Log: slog.Default()}).Handler()
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: ":" + config.Get("PORT", "8080"), Handler: h, ReadHeaderTimeout: 5 * time.Second}
	return srv.ListenAndServe()
}
