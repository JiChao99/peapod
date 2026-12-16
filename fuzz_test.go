package main

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

// Fuzz targets exercise the parsers that consume untrusted input (MCP
// arguments, recorded session files, pasted URL lists, natural-language
// verification clauses). `go test` runs every seed; `go test -fuzz=FuzzXxx`
// explores beyond them.

func FuzzParseVerificationNL(f *testing.F) {
	for _, seed := range []string{
		"url contains /checkout",
		"页面包含 订单已提交",
		"console clean",
		"HTTP status 200",
		"selector #total visible and text contains 42",
		"",
		"...",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		checks, _ := parseVerificationNL(text)
		if len(checks) > 5 {
			t.Fatalf("parseVerificationNL(%q) returned %d checks, want at most 5", text, len(checks))
		}
	})
}

func FuzzMapNavigation(f *testing.F) {
	for _, seed := range [][3]string{
		{"https://example.com", "https://example.jp", "https://example.com/a/b?x=1"},
		{"https://example.com/en/", "https://example.com/ja/", "https://example.com/en/item"},
		{"https://example.com", "https://example.com", ""},
		{"://", "://", "://"},
	} {
		f.Add(seed[0], seed[1], seed[2])
	}
	f.Fuzz(func(t *testing.T, primaryBase, followerBase, raw string) {
		got := mapNavigation(primaryBase, followerBase, raw)
		pb, err1 := url.Parse(primaryBase)
		fb, err2 := url.Parse(followerBase)
		ru, err3 := url.Parse(raw)
		if err1 != nil || err2 != nil || err3 != nil {
			return
		}
		if pb.Scheme == "" || pb.Host == "" || fb.Scheme == "" || fb.Host == "" || ru.Host == "" {
			return
		}
		// A mapped URL must always stay on the follower's origin, never
		// leaked onto some other host.
		if got != "" && originOf(got) != originOf(followerBase) {
			t.Fatalf("mapNavigation(%q, %q, %q) = %q, want follower origin %s", primaryBase, followerBase, raw, got, originOf(followerBase))
		}
	})
}

func FuzzRenderTemplate(f *testing.F) {
	for _, seed := range []string{"https://{host}/{lang}", "https://a.com/{x}/{x}", "{", "}", "{a}/{b}?"} {
		f.Add(seed, "host=a.com\nlang=en\nx=1")
	}
	f.Fuzz(func(t *testing.T, tmpl, rawVars string) {
		vars, _ := parseVars(rawVars)
		out, missing := renderTemplate(tmpl, vars)
		if len(missing) > 0 && out == "" {
			t.Fatalf("renderTemplate(%q) produced nothing with missing %v", tmpl, missing)
		}
	})
}

func FuzzParseVars(f *testing.F) {
	for _, seed := range []string{"host=a.com\nlang=zh-CN", "=x", "a=", "a=b=c", "\n\n", "a=1\na=2"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = parseVars(s)
	})
}

func FuzzCleanRecRelPath(f *testing.F) {
	for _, seed := range []string{"0001/Primary.png", "../../etc/passwd", `a\b\c`, "/abs", "", "..", "a/../b"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, rel string) {
		got := cleanRecRelPath(rel)
		if got == ".." || filepath.IsAbs(got) || strings.HasPrefix(got, ".."+string(filepath.Separator)) {
			t.Fatalf("cleanRecRelPath(%q) escaped: %q", rel, got)
		}
	})
}

func FuzzDetectBulkVariants(f *testing.F) {
	f.Add("https://a.com/en/\nhttps://a.com/ja/")
	f.Add("https://en.a.com/\nhttps://ja.a.com/")
	f.Add("")
	f.Fuzz(func(t *testing.T, raw string) {
		lines := parseURLLines(raw)
		if len(lines) == 0 {
			return
		}
		_, _ = detectBulkVariants(lines)
		_ = inferPlainBases(lines)
	})
}
