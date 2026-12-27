package domain

import (
	"errors"
	"testing"
	"time"
)

func TestApplyNeverGoesBack(t *testing.T) {
	for _, c := range []struct {
		from, result, want Status
		wantErr            bool
	}{
		{StatusProcessing, StatusRequiresAction, StatusRequiresAction, false},
		{StatusRequiresAction, StatusAuthorized, StatusAuthorized, false},
		{StatusProcessing, StatusCaptured, StatusCaptured, false},
		{StatusAuthorized, StatusRequiresAction, StatusAuthorized, false},
		{StatusCaptured, StatusAuthorized, StatusCaptured, false},
		{StatusCaptured, StatusCaptured, StatusCaptured, false},
		{StatusAuthorized, StatusCanceled, StatusCanceled, false},
		{StatusFailed, StatusCaptured, StatusFailed, true},
		{StatusCanceled, StatusCaptured, StatusCanceled, true},
	} {
		p := &Payment{Status: c.from}
		if err := p.Apply(Result{Status: c.result}); p.Status != c.want || (err != nil) != c.wantErr {
			t.Errorf("%s に %s: got %s %v", c.from, c.result, p.Status, err)
		}
	}
}

func TestMissingWaitsBeforeFailing(t *testing.T) {
	now := time.Now()
	p := &Payment{Status: StatusProcessing, CreatedAt: now}
	if p.Missing(now.Add(lostAfter)); p.Status != StatusProcessing {
		t.Fatal("待たずに失敗にしました")
	}
	if p.Missing(now.Add(lostAfter + 1)); p.Status != StatusFailed || p.Reason != ReasonExpired {
		t.Fatalf("got %+v", p)
	}
}

func TestRefundLimit(t *testing.T) {
	now := time.Now()
	p := &Payment{Status: StatusCaptured, Amount: 1000}
	if _, err := p.NewRefund("r", RefundCause{ShopID: "s", SellerOrderID: "o"}, 400, 600, now); err != nil {
		t.Fatal(err)
	}
	if _, err := p.NewRefund("r", RefundCause{ShopID: "s", SellerOrderID: "o"}, 401, 600, now); !errors.Is(err, ErrOverRefund) {
		t.Fatal(err)
	}
	p.Status = StatusAuthorized
	if _, err := p.NewRefund("r", RefundCause{ShopID: "s", SellerOrderID: "o"}, 1, 0, now); !errors.Is(err, ErrNotRefundable) {
		t.Fatal(err)
	}
}

func TestRetryAfter(t *testing.T) {
	for n, want := range map[int]time.Duration{1: 30 * time.Second, 2: time.Minute, 4: 4 * time.Minute, 50: time.Hour} {
		if got := RetryAfter(n); got != want {
			t.Errorf("%d回目: got %v", n, got)
		}
	}
}
