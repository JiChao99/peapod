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
		"\xa2包含 a",
		"",
		"...",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		// The parser returns unrecognized clauses verbatim (trimmed), so the
		// reported clause must always be a substring of the input.
		if _, bad := parseVerificationNL(text); bad != "" && !strings.Contains(text, bad) {
			t.Fatalf("parseVerificationNL(%q) reported %q, which is not in the input", text, bad)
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
		for _, name := range missing {
			if !strings.Contains(out, "{"+name+"}") {
				t.Fatalf("renderTemplate(%q) reported %q missing but left %q", tmpl, name, out)
			}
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
		if got == "" {
			return
		}
		// The viewer joins the cleaned path onto a session directory; the
		// result must always stay inside that directory.
		base := filepath.Join(string(filepath.Separator), "sessions", "s1")
		back, err := filepath.Rel(base, filepath.Join(base, got))
		// Note: no filepath.IsAbs(back) here — a Windows file name like "0:\x"
		// makes Rel return a drive-looking relative path that is still inside
		// base; only a leading ".." actually escapes.
		if err != nil || back == ".." || strings.HasPrefix(back, ".."+string(filepath.Separator)) {
			t.Fatalf("cleanRecRelPath(%q) = %q escapes the session directory (rel %q, err %v)", rel, got, back, err)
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
