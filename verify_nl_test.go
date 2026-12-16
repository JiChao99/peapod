package main

import "testing"

func TestParseVerificationNL(t *testing.T) {
	checks, bad := parseVerificationNL("页面应包含下单成功且 URL 包含 /success")
	if bad != "" {
		t.Fatalf("unexpected bad clause %q", bad)
	}
	if len(checks) != 2 {
		t.Fatalf("checks = %+v, want 2", checks)
	}
	if checks[0].Kind != "text" || checks[0].Operator != "contains" || checks[0].Value != "下单成功" {
		t.Fatalf("text check = %+v", checks[0])
	}
	if checks[1].Kind != "url" || checks[1].Operator != "contains" || checks[1].Value != "/success" {
		t.Fatalf("url check = %+v", checks[1])
	}
}

func TestParseVerificationNLOperators(t *testing.T) {
	cases := []struct {
		in   string
		want verificationCheck
	}{
		{"页面不包含 支付失败", verificationCheck{Kind: "text", Operator: "not_contains", Value: "支付失败"}},
		{"URL 等于 https://example.com/ok", verificationCheck{Kind: "url", Operator: "equals", Value: "https://example.com/ok"}},
		{"状态码 200", verificationCheck{Kind: "http", Operator: "equals", Value: "200"}},
		{"HTTP 成功", verificationCheck{Kind: "http", Operator: "success"}},
		{"console 无错误", verificationCheck{Kind: "console", Operator: "clean"}},
		{"元素 #pay 可见", verificationCheck{Kind: "dom", Selector: "#pay", Operator: "visible"}},
		{"selector .banner exists", verificationCheck{Kind: "dom", Selector: ".banner", Operator: "exists"}},
		{"元素 #total 的文本包含 10.99", verificationCheck{Kind: "text", Selector: "#total", Operator: "contains", Value: "10.99"}},
		{"page contains Order confirmed", verificationCheck{Kind: "text", Operator: "contains", Value: "Order confirmed"}},
	}
	for _, tc := range cases {
		checks, bad := parseVerificationNL(tc.in)
		if bad != "" || len(checks) != 1 {
			t.Fatalf("parse(%q) = %+v bad=%q", tc.in, checks, bad)
		}
		got := checks[0]
		if got != tc.want {
			t.Errorf("parse(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
}

// TestParseVerificationNLInvalidUTF8 guards against slicing the original clause
// with an offset found in strings.ToLower(clause): invalid bytes can expand
// under ToLower and previously pushed that index past the end of the clause.
func TestParseVerificationNLInvalidUTF8(t *testing.T) {
	checks, bad := parseVerificationNL("\xa2包含 a")
	if bad != "" || len(checks) != 1 || checks[0] != (verificationCheck{Kind: "text", Operator: "contains", Value: "a"}) {
		t.Fatalf("parse = %+v bad=%q", checks, bad)
	}
}

func TestParseVerificationNLRejectsUnknownClause(t *testing.T) {
	if _, bad := parseVerificationNL("包含 好的 且 做点别的"); bad == "" {
		t.Fatal("unknown clause was silently dropped")
	}
	if _, bad := parseVerificationNL("console 无错误 且 什么都没说"); bad == "" {
		t.Fatal("unknown mixed clause was accepted")
	}
	if _, bad := parseVerificationNL("状态码 2000"); bad == "" {
		t.Fatal("four-digit status code was accepted as a three-digit status")
	}
}
