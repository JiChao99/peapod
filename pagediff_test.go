package main

import "testing"

func TestComputePageDiff(t *testing.T) {
	snaps := []pageDiffSnapshot{
		{ID: "p1", Name: "en", URL: "https://example.com/en", Title: "Checkout", Text: "Order\nTotal 10.99\nPay now"},
		{ID: "p2", Name: "ja", URL: "https://example.com/ja", Title: "Checkout", Text: "Order\nTotal 10.99\nPay now"},
		{ID: "p3", Name: "staging", URL: "https://staging.example.com/en", Title: "Checkout v2", Text: "Order\nTotal 12.99\nPay now\nExtra"},
	}
	diff := computePageDiff(snaps)
	if len(diff.Pages) != 3 {
		t.Fatalf("pages = %d, want 3", len(diff.Pages))
	}
	if diff.Pages[1].Different || diff.IdenticalCount != 2 || diff.DifferentCount != 1 {
		t.Fatalf("identical page flagged: %+v", diff)
	}
	p3 := diff.Pages[2]
	if !p3.Different || !p3.TitleDifferent || p3.Missing != 1 || p3.ChangedCount != 2 {
		t.Fatalf("differing page = %+v, want title diff, 1 missing, 2 changed", p3)
	}
}

func TestComputePageDiffNormalizesWhitespace(t *testing.T) {
	snaps := []pageDiffSnapshot{
		{ID: "p1", Title: "  Order   confirmed ", Text: "Hello   world\n\nSecond line"},
		{ID: "p2", Title: "Order confirmed", Text: "Hello world\nSecond line"},
	}
	diff := computePageDiff(snaps)
	if diff.Pages[1].Different {
		t.Fatalf("whitespace-only difference flagged: %+v", diff.Pages[1])
	}
}

func TestPageDiffEvalScriptBounded(t *testing.T) {
	if pageDiffEvalScript == "" || !containsAll(pageDiffEvalScript, "document.title", "innerText", ".slice(0, 4000)", "location.href") {
		t.Fatal("page diff script must read bounded title/url/text")
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		found := false
		for i := 0; i+len(p) <= len(s); i++ {
			if s[i:i+len(p)] == p {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
