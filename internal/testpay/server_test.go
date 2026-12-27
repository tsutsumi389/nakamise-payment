package testpay

import (
	"os"
	"testing"
)

// 送金ができる前に保存した記録も読める。時刻のない記録には、保存した時刻を入れる。
func TestLoadOldState(t *testing.T) {
	file := t.TempDir() + "/state.json"
	if err := os.WriteFile(file, []byte(`{"p1":{"id":"p1","amount":1000,"status":"captured","refunds":{"r1":300}},"p2":{"id":"p2","amount":5,"status":"authorized"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Server{StateFile: file}
	for range 2 { // 新しい形で保存し直した後も同じ
		if err := s.load(); err != nil {
			t.Fatal(err)
		}
		p := s.Payments["p1"]
		if len(s.Payments) != 2 || len(s.Payouts) != 0 || p.CapturedAt.IsZero() || p.RefundedAt["r1"].IsZero() || !s.Payments["p2"].CapturedAt.IsZero() {
			t.Fatalf("got %+v", s.records)
		}
		s.save()
	}
}
