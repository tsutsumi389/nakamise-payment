// Package testpay は、手元とテストのための、決済代行会社の代わり。お金は動かない。
//
// 使えるトークン:
//
//	test_ok                すぐに与信が通る
//	test_3ds               本人認証の画面を通ると、与信が通る
//	test_declined          カード会社に断られる
//	test_no_response       与信は通るが、応答が返らない
//	test_capture_declined  与信は通るが、売上の確定を断られる
//	test_refund_declined   売上は確定するが、返金を断られる
package testpay

import (
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"sync"
)

// Payment は代行会社の側の記録。
type Payment struct {
	ID        string           `json:"id"`
	Amount    int64            `json:"amount"`
	Token     string           `json:"token,omitempty"`
	ReturnURL string           `json:"return_url,omitempty"`
	Status    string           `json:"status"`
	Reason    string           `json:"reason,omitempty"`
	ActionURL string           `json:"action_url,omitempty"`
	Refunds   map[string]int64 `json:"refunds,omitempty"`
}

// Server は testpay のAPIと、本人認証の画面を出す。
type Server struct {
	PublicURL string // 本人認証の画面の、お客さまから見たURL
	StateFile string // 空なら、止めると記録が消える
	Log       *slog.Logger

	mu       sync.Mutex
	payments map[string]*Payment
}

// Handler は、StateFile の記録を読み込んで API を返す。
func (s *Server) Handler() (http.Handler, error) {
	s.payments = map[string]*Payment{}
	if s.StateFile != "" {
		b, err := os.ReadFile(s.StateFile)
		if err == nil {
			err = json.Unmarshal(b, &s.payments)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/payments", s.create)
	mux.HandleFunc("GET /v1/payments/{id}", s.on(func(*Payment, *http.Request) int { return http.StatusOK }))
	mux.HandleFunc("POST /v1/payments/{id}/capture", s.on(capture))
	mux.HandleFunc("POST /v1/payments/{id}/cancel", s.on(cancel))
	mux.HandleFunc("POST /v1/payments/{id}/refunds", s.on(refund))
	mux.HandleFunc("GET /3ds/{id}", s.showChallenge)
	mux.HandleFunc("POST /3ds/{id}", s.answerChallenge)
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	return mux, nil
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var p Payment
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&p); err != nil || p.ID == "" || p.Amount < 1 {
		http.Error(w, "invalid", http.StatusBadRequest)
		return
	}
	switch p.Token {
	case "test_ok", "test_no_response", "test_capture_declined", "test_refund_declined":
		p.Status = "authorized"
	case "test_3ds":
		p.Status, p.ActionURL = "requires_action", s.PublicURL+"/3ds/"+p.ID
	case "test_declined":
		p.Status, p.Reason = "failed", "declined"
	default:
		http.Error(w, "unknown token", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	if done, ok := s.payments[p.ID]; ok {
		p = *done
	} else {
		s.payments[p.ID] = &p
		s.save()
	}
	b, _ := json.Marshal(p)
	s.mu.Unlock()
	if p.Token == "test_no_response" {
		<-r.Context().Done() // 相手が待つのをやめるまで返さない
		return
	}
	_, _ = w.Write(b)
}

// on は、ある決済への操作を1つずつ行う。
func (s *Server) on(do func(*Payment, *http.Request) int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		p, ok := s.payments[r.PathValue("id")]
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		code := do(p, r)
		s.save()
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(p)
	}
}

func capture(p *Payment, _ *http.Request) int {
	if p.Status == "authorized" {
		p.Status = "captured"
		if p.Token == "test_capture_declined" {
			p.Status, p.Reason = "failed", "declined"
		}
	}
	return http.StatusOK
}

func cancel(p *Payment, _ *http.Request) int {
	if p.Status == "authorized" || p.Status == "requires_action" {
		p.Status, p.ActionURL = "canceled", ""
	}
	return http.StatusOK
}

func refund(p *Payment, r *http.Request) int {
	var in struct {
		ID     string `json:"id"`
		Amount int64  `json:"amount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.ID == "" || in.Amount < 1 {
		return http.StatusBadRequest
	}
	if _, done := p.Refunds[in.ID]; done {
		return http.StatusOK
	}
	total := in.Amount
	for _, n := range p.Refunds {
		total += n
	}
	if p.Status != "captured" || total > p.Amount || p.Token == "test_refund_declined" {
		return http.StatusUnprocessableEntity
	}
	if p.Refunds == nil {
		p.Refunds = map[string]int64{}
	}
	p.Refunds[in.ID] = in.Amount
	return http.StatusOK
}

var challenge = template.Must(template.New("").Parse(`<!DOCTYPE html>
<html lang="ja"><meta charset="utf-8"><meta name="viewport" content="width=device-width">
<title>本人認証（テスト）</title>
<style>
body{margin:0;min-height:100dvh;display:grid;place-items:center;background:#f4f4f6;color:#18181b;font:1rem/1.75 "Hiragino Sans","Noto Sans JP",sans-serif}
main{width:min(100% - 32px,420px);padding:32px;border-radius:28px;background:#fff}
h1{margin:0 0 8px;font-size:1.25rem}p{margin:0 0 24px;color:#62626b}
button{width:100%;min-height:48px;margin-top:12px;border:0;border-radius:999px;background:#18181b;color:#fff;font:inherit;font-weight:700;cursor:pointer}
button+button{background:#f4f4f6;color:#18181b}
</style>
<main><h1>カード会社の本人認証（テスト）</h1>
<p>{{.Amount}}円の支払いを確認します。これはテスト用の画面で、実際の支払いは発生しません。</p>
<form method="post"><button name="result" value="ok">認証する</button><button name="result" value="ng">認証しない</button></form></main></html>`))

func (s *Server) showChallenge(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	p, ok := s.payments[r.PathValue("id")]
	var view Payment
	if ok {
		view = *p
	}
	s.mu.Unlock()
	switch {
	case !ok:
		http.NotFound(w, r)
	case view.Status != "requires_action":
		http.Redirect(w, r, view.ReturnURL, http.StatusSeeOther)
	default:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = challenge.Execute(w, view)
	}
}

func (s *Server) answerChallenge(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.payments[r.PathValue("id")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if p.Status == "requires_action" {
		p.Status, p.ActionURL = "authorized", ""
		if r.FormValue("result") != "ok" {
			p.Status, p.Reason = "failed", "authentication_failed"
		}
		s.save()
	}
	http.Redirect(w, r, p.ReturnURL, http.StatusSeeOther)
}

// save は記録を保存する。mu を持って呼ぶ。
func (s *Server) save() {
	if s.StateFile == "" {
		return
	}
	b, err := json.Marshal(s.payments)
	if err == nil {
		tmp := s.StateFile + ".tmp"
		if err = os.WriteFile(tmp, b, 0o600); err == nil {
			err = os.Rename(tmp, s.StateFile)
		}
	}
	if err != nil {
		s.Log.Error("記録を保存できませんでした", "error", err)
	}
}
