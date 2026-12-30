package main

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	orderv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/order/v1"
	paymentv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/payment/v1"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/payment/v1/paymentv1connect"
	settlementv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/settlement/v1"
	"github.com/tsutsumi389/nakamise-service-kit/app"
	"github.com/tsutsumi389/nakamise-service-kit/authn"
	"github.com/tsutsumi389/nakamise-service-kit/event"
	"github.com/tsutsumi389/nakamise-service-kit/postgres"
	"github.com/tsutsumi389/nakamise-service-kit/testkit"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/tsutsumi389/nakamise-payment/db"
	gateway "github.com/tsutsumi389/nakamise-payment/internal/adapter/testpay"
	"github.com/tsutsumi389/nakamise-payment/internal/testpay"
)

type env struct {
	t   *testing.T
	app *app.App
	url string
	psp *httptest.Server
	// down を true にすると、代行会社が 502 を返す。
	down atomic.Bool
	paymentv1connect.PaymentServiceClient
}

func start(t *testing.T) *env {
	e := &env{t: t}
	var psp http.Handler
	e.psp = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e.down.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		psp.ServeHTTP(w, r)
	}))
	h, err := (&testpay.Server{PublicURL: "http://" + e.psp.Listener.Addr().String(), StateFile: t.TempDir() + "/state.json", Log: slog.Default()}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	psp = h
	e.psp.Start()
	t.Cleanup(e.psp.Close)
	e.app, e.url = testkit.Serve(t, db.Migrations(), func(a *app.App) error { return setup(a, gateway.NewGateway(e.psp.URL, 300*time.Millisecond)) })
	e.PaymentServiceClient = e.service("order")
	return e
}

func (e *env) service(name string) paymentv1connect.PaymentServiceClient {
	return paymentv1connect.NewPaymentServiceClient(http.DefaultClient, e.url, testkit.As(authn.Principal{Subject: name, Kind: authn.KindService}))
}

func (e *env) as(k authn.Kind) paymentv1connect.PaymentServiceClient {
	return paymentv1connect.NewPaymentServiceClient(http.DefaultClient, e.url, testkit.As(authn.Principal{Subject: "x", Kind: k, Roles: []string{"admin"}}))
}

func request(key, token string, amount int64) *connect.Request[paymentv1.AuthorizePaymentRequest] {
	return connect.NewRequest(&paymentv1.AuthorizePaymentRequest{OrderId: "o-" + key, AmountYen: amount, PaymentMethodToken: token, ReturnUrl: "http://shop.test/return?order=" + key, IdempotencyKey: key})
}

func (e *env) authorize(key, token string, want paymentv1.PaymentStatus) *paymentv1.Payment {
	e.t.Helper()
	res, err := e.AuthorizePayment(e.t.Context(), request(key, token, 1000))
	if err != nil {
		e.t.Fatal(err)
	}
	if got := res.Msg.GetPayment(); got.GetStatus() != want {
		e.t.Fatalf("got %v, want %v", got, want)
	}
	return res.Msg.GetPayment()
}

func (e *env) sync(id string) *paymentv1.Payment {
	e.t.Helper()
	res, err := e.SyncPayment(e.t.Context(), connect.NewRequest(&paymentv1.SyncPaymentRequest{PaymentId: id}))
	if err != nil {
		e.t.Fatal(err)
	}
	return res.Msg.GetPayment()
}

func (e *env) capture(id string) *paymentv1.Payment {
	e.t.Helper()
	res, err := e.CapturePayment(e.t.Context(), connect.NewRequest(&paymentv1.CapturePaymentRequest{PaymentId: id}))
	if err != nil {
		e.t.Fatal(err)
	}
	return res.Msg.GetPayment()
}

func (e *env) get(id string) *paymentv1.Payment {
	e.t.Helper()
	res, err := e.as(authn.KindStaff).GetPayment(e.t.Context(), connect.NewRequest(&paymentv1.GetPaymentRequest{PaymentId: id}))
	if err != nil {
		e.t.Fatal(err)
	}
	return res.Msg.GetPayment()
}

func (e *env) count(q string, args ...any) (n int) {
	e.t.Helper()
	if err := e.app.DB.QueryRow(e.t.Context(), q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// cancelOrder は order の代わりに、店舗別注文の取消を知らせる。
func (e *env) cancelOrder(payment, sellerOrder string, yen int64) {
	e.t.Helper()
	e.publish(&orderv1.SellerOrderCanceled{PaymentId: payment, SellerOrderId: sellerOrder, RefundYen: yen})
}

func (e *env) publish(m proto.Message) {
	e.t.Helper()
	ctx := e.t.Context()
	if err := postgres.InTx(ctx, e.app.DB, func(tx pgx.Tx) error {
		return event.NewOutbox("order").Add(ctx, tx, "shop-a", time.Now(), m)
	}); err != nil {
		e.t.Fatal(err)
	}
}

func wantCode(t *testing.T, what string, err error, want connect.Code) {
	t.Helper()
	if err == nil || connect.CodeOf(err) != want {
		t.Fatalf("%s: got %v, want %v", what, err, want)
	}
}

const (
	processing     = paymentv1.PaymentStatus_PAYMENT_STATUS_PROCESSING
	requiresAction = paymentv1.PaymentStatus_PAYMENT_STATUS_REQUIRES_ACTION
	authorized     = paymentv1.PaymentStatus_PAYMENT_STATUS_AUTHORIZED
	captured       = paymentv1.PaymentStatus_PAYMENT_STATUS_CAPTURED
	canceled       = paymentv1.PaymentStatus_PAYMENT_STATUS_CANCELED
	failed         = paymentv1.PaymentStatus_PAYMENT_STATUS_FAILED
)

func TestAuthorizeAndCapture(t *testing.T) {
	e := start(t)
	var wg sync.WaitGroup
	for range 5 { // 同時に送り直しても、決済は1つ
		wg.Go(func() { _, _ = e.AuthorizePayment(t.Context(), request("k", "test_ok", 1000)) })
	}
	wg.Wait()
	p := e.authorize("k", "test_ok", authorized)
	if n := e.count(`SELECT count(*) FROM payments`); n != 1 {
		t.Fatalf("決済が %d 件です", n)
	}
	_, err := e.AuthorizePayment(t.Context(), request("k", "test_ok", 2000))
	wantCode(t, "同じ鍵で別の金額", err, connect.CodeAlreadyExists)
	for range 2 {
		if got := e.capture(p.GetId()); got.GetStatus() != captured {
			t.Fatalf("got %v", got)
		}
	}
	// 確定した後の取消は、確定した決済をそのまま返す。
	res, err := e.CancelPayment(t.Context(), connect.NewRequest(&paymentv1.CancelPaymentRequest{PaymentId: p.GetId()}))
	if err != nil || res.Msg.GetPayment().GetStatus() != captured {
		t.Fatalf("got %v %v", res, err)
	}
}

func TestDeclined(t *testing.T) {
	e := start(t)
	for _, token := range []string{"test_declined", "unknown"} {
		p := e.authorize(token, token, failed)
		if p.GetFailureReason() != paymentv1.PaymentFailureReason_PAYMENT_FAILURE_REASON_DECLINED {
			t.Fatalf("got %v", p)
		}
		_, err := e.CapturePayment(t.Context(), connect.NewRequest(&paymentv1.CapturePaymentRequest{PaymentId: p.GetId()}))
		wantCode(t, "断られた決済の確定", err, connect.CodeFailedPrecondition)
	}
	if p := e.capture(e.authorize("c", "test_capture_declined", authorized).GetId()); p.GetStatus() != failed {
		t.Fatalf("got %v", p)
	}
}

func TestAuthentication(t *testing.T) {
	e := start(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for answer, want := range map[string]paymentv1.PaymentStatus{"ok": authorized, "ng": failed} {
		p := e.authorize(answer, "test_3ds", requiresAction)
		if !strings.HasPrefix(p.GetActionUrl(), e.psp.URL+"/3ds/") {
			t.Fatalf("got %v", p)
		}
		if got := e.sync(p.GetId()); got.GetStatus() != requiresAction {
			t.Fatalf("got %v", got)
		}
		res, err := client.PostForm(p.GetActionUrl(), url.Values{"result": {answer}})
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if got := res.Header.Get("Location"); got != "http://shop.test/return?order="+answer {
			t.Fatalf("戻り先が違います: %s", got)
		}
		if got := e.sync(p.GetId()); got.GetStatus() != want || got.GetActionUrl() != "" {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	p := e.authorize("abandoned", "test_3ds", requiresAction)
	res, err := e.CancelPayment(t.Context(), connect.NewRequest(&paymentv1.CancelPaymentRequest{PaymentId: p.GetId()}))
	if err != nil || res.Msg.GetPayment().GetStatus() != canceled {
		t.Fatalf("got %v %v", res, err)
	}
}

// 応答が返らなくても失敗と決めつけず、照会で結果が分かる。
func TestNoResponseIsNotFailure(t *testing.T) {
	e := start(t)
	p := e.authorize("k", "test_no_response", processing)
	if got := e.sync(p.GetId()); got.GetStatus() != authorized {
		t.Fatalf("got %v", got)
	}
}

func TestGatewayDown(t *testing.T) {
	e := start(t)
	held := e.authorize("k", "test_ok", authorized)
	e.down.Store(true)
	lost := e.authorize("lost", "test_ok", processing)
	_, err := e.CapturePayment(t.Context(), connect.NewRequest(&paymentv1.CapturePaymentRequest{PaymentId: held.GetId()}))
	wantCode(t, "代行会社の停止中の確定", err, connect.CodeUnavailable)
	e.down.Store(false)
	if got := e.capture(held.GetId()); got.GetStatus() != captured {
		t.Fatalf("got %v", got)
	}
	// 依頼が届いていなかった決済は、しばらく待ってから失敗にする。
	if got := e.sync(lost.GetId()); got.GetStatus() != processing {
		t.Fatalf("got %v", got)
	}
	if _, err := e.app.DB.Exec(t.Context(), `UPDATE payments SET created_at = now() - interval '2 minutes' WHERE id = $1`, lost.GetId()); err != nil {
		t.Fatal(err)
	}
	if got := e.sync(lost.GetId()); got.GetStatus() != failed {
		t.Fatalf("got %v", got)
	}
}

func TestRefundOnCancel(t *testing.T) {
	e := start(t)
	p := e.authorize("k", "test_ok", authorized)
	e.capture(p.GetId())
	e.cancelOrder(p.GetId(), "so-1", 400)
	e.cancelOrder(p.GetId(), "so-1", 400) // 同じ取消が2回届いても、返金は1回
	testkit.Eventually(t, "返金", func() bool { return e.get(p.GetId()).GetRefundedYen() == 400 })
	e.cancelOrder(p.GetId(), "so-2", 600)
	testkit.Eventually(t, "残りの返金", func() bool { return e.get(p.GetId()).GetRefundedYen() == 1000 })
	if got := e.get(p.GetId()); len(got.GetRefunds()) != 2 || got.GetRefunds()[0].GetStatus() != paymentv1.RefundStatus_REFUND_STATUS_SUCCEEDED {
		t.Fatalf("got %v", got)
	}
	if n := e.count(`SELECT count(*) FROM kit.outbox WHERE subject LIKE '%PaymentRefunded'`); n != 2 {
		t.Fatalf("返金の知らせが %d 件です", n)
	}
}

// 1つの店舗別注文で何度も返品できる。同じ返品では1回だけ、払われた額を超えずに返金する。
func TestRefundOnReturn(t *testing.T) {
	e := start(t)
	p := e.authorize("k", "test_ok", authorized)
	e.capture(p.GetId())
	complete := func(id string, yen int64) {
		e.publish(&orderv1.ReturnCompleted{PaymentId: p.GetId(), SellerOrderId: "so-1", ReturnId: id, RefundYen: yen})
	}
	complete("r1", 300)
	complete("r1", 300)
	complete("r2", 200)
	complete("r3", 0) // 検品で受け入れなかった
	testkit.Eventually(t, "返金", func() bool { return e.get(p.GetId()).GetRefundedYen() == 500 })
	testkit.Eventually(t, "すべての処理", func() bool { return e.count(`SELECT count(*) FROM kit.inbox`) == 4 })
	if got := e.get(p.GetId()).GetRefunds(); len(got) != 2 || got[0].GetReturnId() == "" {
		t.Fatalf("got %v", got)
	}
}

func TestRefundRetriesAndRefusal(t *testing.T) {
	e := start(t)
	p := e.authorize("k", "test_ok", authorized)
	e.capture(p.GetId())
	e.down.Store(true)
	e.cancelOrder(p.GetId(), "so-1", 400)
	testkit.Eventually(t, "1回目の依頼", func() bool { return e.count(`SELECT count(*) FROM refunds WHERE attempts = 1`) == 1 })
	e.down.Store(false)
	if got := e.get(p.GetId()); got.GetRefunds()[0].GetStatus() != paymentv1.RefundStatus_REFUND_STATUS_PENDING {
		t.Fatalf("got %v", got)
	}
	if _, err := e.app.DB.Exec(t.Context(), `UPDATE refunds SET next_attempt_at = now()`); err != nil {
		t.Fatal(err)
	}
	testkit.Eventually(t, "やり直し", func() bool { return e.get(p.GetId()).GetRefundedYen() == 400 })

	refused := e.authorize("r", "test_refund_declined", authorized)
	e.capture(refused.GetId())
	e.cancelOrder(refused.GetId(), "so-2", 1000)
	testkit.Eventually(t, "断られた返金", func() bool {
		r := e.get(refused.GetId()).GetRefunds()
		return len(r) == 1 && r[0].GetStatus() == paymentv1.RefundStatus_REFUND_STATUS_FAILED
	})
	if n := e.count(`SELECT count(*) FROM kit.outbox WHERE subject LIKE '%RefundFailed'`); n != 1 {
		t.Fatalf("断られた知らせが %d 件です", n)
	}
}

func TestOnlyServicesCanMoveMoney(t *testing.T) {
	e := start(t)
	p := e.authorize("k", "test_ok", authorized)
	for _, k := range []authn.Kind{authn.KindMember, authn.KindSeller, authn.KindStaff} {
		c := e.as(k)
		_, err := c.AuthorizePayment(t.Context(), request("z", "test_ok", 1))
		wantCode(t, string(k)+" の与信", err, connect.CodePermissionDenied)
		_, err = c.CapturePayment(t.Context(), connect.NewRequest(&paymentv1.CapturePaymentRequest{PaymentId: p.GetId()}))
		wantCode(t, string(k)+" の確定", err, connect.CodePermissionDenied)
		_, err = c.CancelPayment(t.Context(), connect.NewRequest(&paymentv1.CancelPaymentRequest{PaymentId: p.GetId()}))
		wantCode(t, string(k)+" の取消", err, connect.CodePermissionDenied)
	}
	_, err := e.as(authn.KindMember).GetPayment(t.Context(), connect.NewRequest(&paymentv1.GetPaymentRequest{PaymentId: p.GetId()}))
	wantCode(t, "会員の閲覧", err, connect.CodePermissionDenied)
	reviewer := paymentv1connect.NewPaymentServiceClient(http.DefaultClient, e.url, testkit.As(authn.Principal{Subject: "x", Kind: authn.KindStaff, Roles: []string{"product_reviewer"}}))
	_, err = reviewer.GetPayment(t.Context(), connect.NewRequest(&paymentv1.GetPaymentRequest{PaymentId: p.GetId()}))
	wantCode(t, "担当でない運営の閲覧", err, connect.CodePermissionDenied)
}

// 同じ依頼では1回だけ送金し、断られたら知らせる。結果が分からない間は失敗にしない。
func TestPayout(t *testing.T) {
	e := start(t)
	e.down.Store(true)
	for range 2 {
		e.publish(&settlementv1.PayoutRequested{SettlementId: "s1", Attempt: 1, AmountYen: 5000})
	}
	testkit.Eventually(t, "1回目の依頼", func() bool {
		return e.count(`SELECT count(*) FROM payouts WHERE attempts = 1 AND status = 'pending'`) == 1
	})
	e.down.Store(false)
	if _, err := e.app.DB.Exec(t.Context(), `UPDATE payouts SET next_attempt_at = now()`); err != nil {
		t.Fatal(err)
	}
	e.publish(&settlementv1.PayoutRequested{SettlementId: "s2", Attempt: 1, AmountYen: 50}) // testpay が断る額
	testkit.Eventually(t, "送金の結果", func() bool {
		return e.count(`SELECT count(*) FROM kit.outbox WHERE subject LIKE '%PayoutSucceeded'`) == 1 && e.count(`SELECT count(*) FROM kit.outbox WHERE subject LIKE '%PayoutFailed'`) == 1
	})
	if n := e.count(`SELECT count(*) FROM payouts`); n != 2 {
		t.Fatalf("送金が %d 件です", n)
	}
}

// 動いたお金を代行会社の記録と突き合わせ、額の違いと、片方にしかない記録を見つける。
func TestMovements(t *testing.T) {
	e := start(t)
	p := e.authorize("k", "test_ok", authorized)
	e.capture(p.GetId())
	e.cancelOrder(p.GetId(), "so-1", 400)
	e.publish(&settlementv1.PayoutRequested{SettlementId: "s1", Attempt: 1, AmountYen: 500})
	testkit.Eventually(t, "返金と送金", func() bool { return e.count(`SELECT count(*) FROM movements`) == 3 })
	e.authorize("held", "test_ok", authorized) // 確定していない決済は動きに入らない

	list := func(c paymentv1connect.PaymentServiceClient, from, to time.Duration) (map[paymentv1.MovementKind]*paymentv1.Movement, error) {
		now := time.Now()
		r, err := c.ListMovements(t.Context(), connect.NewRequest(&paymentv1.ListMovementsRequest{From: timestamppb.New(now.Add(from)), To: timestamppb.New(now.Add(to))}))
		if err != nil {
			return nil, err
		}
		res := map[paymentv1.MovementKind]*paymentv1.Movement{}
		for _, m := range r.Msg.GetMovements() {
			res[m.GetKind()] = m
		}
		return res, nil
	}
	accounting := e.service("accounting")
	const charge, refund, payout = paymentv1.MovementKind_MOVEMENT_KIND_CHARGE, paymentv1.MovementKind_MOVEMENT_KIND_REFUND, paymentv1.MovementKind_MOVEMENT_KIND_PAYOUT
	got, err := list(accounting, -time.Hour, time.Minute)
	if err != nil || len(got) != 3 {
		t.Fatalf("got %v %v", got, err)
	}
	for k, want := range map[paymentv1.MovementKind]int64{charge: 1000, refund: 400, payout: 500} {
		if m := got[k]; m.GetRecordedYen() != want || m.GetProviderYen() != want || m.GetId() == "" {
			t.Errorf("got %v", m)
		}
	}
	if got, err := list(accounting, -3*time.Hour, -2*time.Hour); err != nil || len(got) != 0 {
		t.Fatalf("期間の外の動きが入っています: %v %v", got, err)
	}

	if _, err := e.app.DB.Exec(t.Context(), `UPDATE refunds SET amount_yen = 401`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.app.DB.Exec(t.Context(), `UPDATE payouts SET status = 'pending', next_attempt_at = now() + interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	got, err = list(accounting, -time.Hour, time.Minute)
	if err != nil || got[refund].GetRecordedYen() != 401 || got[refund].GetProviderYen() != 400 || got[payout].GetRecordedYen() != 0 || got[payout].GetProviderYen() != 500 {
		t.Fatalf("got %v %v", got, err)
	}

	_, err = list(accounting, time.Hour, 0)
	wantCode(t, "逆の期間", err, connect.CodeInvalidArgument)
	_, err = list(e.as(authn.KindStaff), -time.Hour, 0)
	wantCode(t, "運営の閲覧", err, connect.CodePermissionDenied)
	_, err = list(e.service("order"), -time.Hour, 0)
	wantCode(t, "注文のサービスの閲覧", err, connect.CodePermissionDenied)
	_, err = accounting.AuthorizePayment(t.Context(), request("k2", "test_ok", 1000))
	wantCode(t, "会計のサービスの与信", err, connect.CodePermissionDenied)
	_, err = accounting.GetPayment(t.Context(), connect.NewRequest(&paymentv1.GetPaymentRequest{PaymentId: p.GetId()}))
	wantCode(t, "会計のサービスの閲覧", err, connect.CodePermissionDenied)
}
