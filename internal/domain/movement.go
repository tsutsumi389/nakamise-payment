package domain

import "time"

// MovementKind は、お金の動きの種類。
type MovementKind string

const (
	MovementCharge MovementKind = "charge"
	MovementRefund MovementKind = "refund"
	MovementPayout MovementKind = "payout"
)

// Movement は、片方の記録にある、動いたお金の1件。
type Movement struct {
	Kind   MovementKind
	ID     string
	Amount int64
	At     time.Time
}

// Match は、同じ動きについての両方の記録。片方にないときは、その額が 0 になる。
type Match struct {
	Movement // Amount はこちらの記録の額
	Provider int64
}

// MatchMovements は、[from, to) に動いたお金を、代行会社の記録と突き合わせる。
// 2つの記録の時刻は少しずれるので、ours と theirs には期間の外の記録も入れてよい。
func MatchMovements(ours, theirs []Movement, from, to time.Time) []Match {
	in := func(m Movement) bool { return !m.At.Before(from) && m.At.Before(to) }
	type key struct {
		kind MovementKind
		id   string
	}
	provider := map[key]int64{}
	for _, m := range theirs {
		provider[key{m.Kind, m.ID}] = m.Amount
	}
	known := map[key]bool{}
	var res []Match
	for _, m := range ours {
		k := key{m.Kind, m.ID}
		known[k] = true
		if in(m) {
			res = append(res, Match{Movement: m, Provider: provider[k]})
		}
	}
	for _, m := range theirs {
		if in(m) && !known[key{m.Kind, m.ID}] {
			amount := m.Amount
			m.Amount = 0
			res = append(res, Match{Movement: m, Provider: amount})
		}
	}
	return res
}
