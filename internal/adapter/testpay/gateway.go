// Package testpay は、テスト用の決済代行 testpay につなぐ。
// 本番の代行会社を決めたら、同じ形の接続部品を隣に加える。
package testpay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/tsutsumi389/nakamise-payment/internal/domain"
	"github.com/tsutsumi389/nakamise-payment/internal/usecase"
)

// DefaultTimeout は、返答を待つ長さの既定。order の待ち時間より短くする。
const DefaultTimeout = 3 * time.Second

// Gateway は usecase.Gateway の実装。
type Gateway struct {
	url  string
	http *http.Client
}

func NewGateway(url string, timeout time.Duration) *Gateway {
	return &Gateway{url: url, http: &http.Client{Timeout: timeout}}
}

func (g *Gateway) Authorize(ctx context.Context, in usecase.GatewayPayment) (domain.Result, error) {
	r, code, err := g.call(ctx, http.MethodPost, "/v1/payments", map[string]any{
		"id": in.PaymentID, "amount": in.Amount, "token": in.Token, "return_url": in.ReturnURL,
	})
	if err == nil && code == http.StatusBadRequest { // 使えないトークン
		return domain.Result{Status: domain.StatusFailed, Reason: domain.ReasonDeclined}, nil
	}
	return result(r, code, err)
}

func (g *Gateway) Find(ctx context.Context, id string) (domain.Result, error) {
	return result(g.call(ctx, http.MethodGet, "/v1/payments/"+url.PathEscape(id), nil))
}

func (g *Gateway) Capture(ctx context.Context, id string) (domain.Result, error) {
	return result(g.call(ctx, http.MethodPost, "/v1/payments/"+url.PathEscape(id)+"/capture", nil))
}

func (g *Gateway) Cancel(ctx context.Context, id string) (domain.Result, error) {
	return result(g.call(ctx, http.MethodPost, "/v1/payments/"+url.PathEscape(id)+"/cancel", nil))
}

func (g *Gateway) Refund(ctx context.Context, refundID, paymentID string, amount int64) error {
	_, code, err := g.call(ctx, http.MethodPost, "/v1/payments/"+url.PathEscape(paymentID)+"/refunds", map[string]any{"id": refundID, "amount": amount})
	if err == nil && code == http.StatusUnprocessableEntity {
		return domain.ErrRefused
	}
	return requireOK(code, err)
}

func (g *Gateway) Payout(ctx context.Context, payoutID, shopID string, amount int64) error {
	_, code, err := g.call(ctx, http.MethodPost, "/v1/payouts", map[string]any{"id": payoutID, "destination": shopID, "amount": amount})
	if err == nil && code == http.StatusUnprocessableEntity {
		return domain.ErrRefused
	}
	return requireOK(code, err)
}

func (g *Gateway) Movements(ctx context.Context, from, to time.Time) ([]domain.Movement, error) {
	q := url.Values{"from": {from.Format(time.RFC3339Nano)}, "to": {to.Format(time.RFC3339Nano)}}
	r, code, err := g.call(ctx, http.MethodGet, "/v1/movements?"+q.Encode(), nil)
	if err := requireOK(code, err); err != nil {
		return nil, err
	}
	res := make([]domain.Movement, len(r.Movements))
	for i, m := range r.Movements {
		res[i] = domain.Movement{Kind: domain.MovementKind(m.Kind), ID: m.ID, Amount: m.Amount, At: m.At}
	}
	return res, nil
}

type response struct {
	Movements []struct {
		Kind   string    `json:"kind"`
		ID     string    `json:"id"`
		Amount int64     `json:"amount"`
		At     time.Time `json:"at"`
	} `json:"movements"`
	Status    string `json:"status"`
	Reason    string `json:"reason"`
	ActionURL string `json:"action_url"`
}

func (g *Gateway) call(ctx context.Context, method, path string, body any) (r response, code int, err error) {
	b, err := json.Marshal(body)
	if err != nil {
		return r, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, method, g.url+path, bytes.NewReader(b))
	if err != nil {
		return r, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := g.http.Do(req)
	if err != nil {
		return r, 0, fmt.Errorf("%w: %w", domain.ErrUnavailable, err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusOK {
		if err := json.NewDecoder(res.Body).Decode(&r); err != nil {
			return r, 0, fmt.Errorf("%w: %w", domain.ErrUnavailable, err)
		}
	}
	return r, res.StatusCode, nil
}

func requireOK(code int, err error) error {
	switch {
	case err != nil:
		return err
	case code == http.StatusNotFound:
		return usecase.ErrNotAtGateway
	case code != http.StatusOK:
		return fmt.Errorf("%w: testpay が %d を返しました", domain.ErrUnavailable, code)
	}
	return nil
}

func result(r response, code int, err error) (domain.Result, error) {
	if err := requireOK(code, err); err != nil {
		return domain.Result{}, err
	}
	switch s := domain.Status(r.Status); s {
	case domain.StatusRequiresAction, domain.StatusAuthorized, domain.StatusCaptured, domain.StatusCanceled, domain.StatusFailed:
		return domain.Result{Status: s, Reason: domain.FailureReason(r.Reason), ActionURL: r.ActionURL}, nil
	}
	return domain.Result{}, fmt.Errorf("%w: 知らない状態 %q", domain.ErrUnavailable, r.Status)
}
