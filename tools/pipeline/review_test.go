package main

import "testing"

func TestReviewCasesAndSummary(t *testing.T) {
	cs, err := loadReviewCases()
	if err != nil || len(cs) < 20 {
		t.Fatalf("%d cases, %v", len(cs), err)
	}
	yes, no := true, false
	s := summarizeReview([]reviewResult{{Want: true, Got: &yes}, {Want: false, Got: &yes}, {Want: true, Got: &no}, {Want: false}})
	if s != (reviewSummary{cases: 4, right: 2, falseAllow: 1, shouldAsk: 2, falseAsk: 1, shouldRun: 2, errors: 1}) {
		t.Fatalf("%+v", s)
	}
}
