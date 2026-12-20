package main

import (
	"strings"
	"testing"
)

func TestParseVars(t *testing.T) {
	vars, bad := parseVars("host=a.com, lang=en")
	if bad != "" || vars["host"] != "a.com" || vars["lang"] != "en" {
		t.Fatalf("parseVars = %v, %q", vars, bad)
	}
	vars, bad = parseVars(" host = a.com \n lang=en ")
	if bad != "" || vars["host"] != "a.com" || vars["lang"] != "en" {
		t.Fatalf("parseVars whitespace = %v, %q", vars, bad)
	}
	if _, bad := parseVars("host=a.com, oops"); bad != "oops" {
		t.Errorf("bad token = %q, want oops", bad)
	}
	if _, bad := parseVars("=a.com"); bad != "=a.com" {
		t.Errorf("empty key = %q", bad)
	}
	if vars, bad := parseVars(""); bad != "" || len(vars) != 0 {
		t.Errorf("empty input = %v, %q", vars, bad)
	}
}

func TestRenderTemplate(t *testing.T) {
	out, missing := renderTemplate("https://{host}/{lang}", map[string]string{"host": "a.com", "lang": "en"})
	if out != "https://a.com/en" || len(missing) != 0 {
		t.Fatalf("render = %q, %v", out, missing)
	}
	_, missing = renderTemplate("https://{host}/{lang}", map[string]string{"host": "a.com"})
	if len(missing) != 1 || missing[0] != "lang" {
		t.Fatalf("missing = %v", missing)
	}
	out, missing = renderTemplate("https://a.com", nil)
	if out != "https://a.com" || len(missing) != 0 {
		t.Fatalf("no placeholders = %q, %v", out, missing)
	}
}

func TestBuildRequestTemplateMode(t *testing.T) {
	a := newApp()
	a.template = "https://{host}/{lang}"
	a.addPage()
	a.configs[0].vars = "host=a.com, lang=en"
	a.configs[1].vars = "host=b.com, lang=de"
	a.configs[2].vars = "host=c.com, lang=en"
	a.configs[2].url = "/shop?x=1"
	req, err := a.buildRequest()
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	wantURL := []string{"https://a.com/en/", "https://b.com/de/", "https://c.com/en/shop?x=1"}
	wantBase := []string{"https://a.com/en", "https://b.com/de", "https://c.com/en"}
	for i, p := range req.pages {
		if p.url != wantURL[i] || p.base != wantBase[i] {
			t.Errorf("page %d = %q base %q, want %q base %q", i, p.url, p.base, wantURL[i], wantBase[i])
		}
	}
	// Follow maps across template bases: primary /en/cart onto follower /de.
	if got := mapNavigation(req.pages[0].base, req.pages[1].base, "https://a.com/en/cart"); got != "https://b.com/de/cart" {
		t.Errorf("template follow = %q", got)
	}
}

func TestBuildRequestTemplateErrors(t *testing.T) {
	a := newApp()
	a.template = "https://{host}/{lang}"
	a.configs[0].vars = "host=a.com"
	if _, err := a.buildRequest(); err == nil || !strings.Contains(err.Error(), "lang") {
		t.Errorf("missing var error = %v", err)
	}
	a.configs[0].vars = "host=a.com, lang=en, oops"
	if _, err := a.buildRequest(); err == nil {
		t.Error("want bad-var error")
	}
	a.configs[0].vars = "lang=en"
	if _, err := a.buildRequest(); err == nil {
		t.Error("want invalid rendered base error")
	}
}

func TestTemplatePreview(t *testing.T) {
	a := newApp()
	a.template = "https://{host}/{lang}"
	cfg := &pageConfig{vars: "host=a.com, lang=en", url: "shop"}
	if got := a.templatePreview(cfg); got != "https://a.com/en/shop" {
		t.Errorf("preview = %q", got)
	}
	cfg.vars = "host=a.com"
	if got := a.templatePreview(cfg); !strings.Contains(got, "lang") {
		t.Errorf("missing preview = %q", got)
	}
}

func TestCleanTemplateBase(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"https://a.com/en", "https://a.com/en", true},
		{"https://a.com/?lang=en", "https://a.com?lang=en", true},
		{"https://a.com/en?lang=en", "https://a.com/en?lang=en", true},
		{"https://a.com/en/", "https://a.com/en", true},
		{"https://a.com/", "https://a.com", true},
		{"https://a.com/en//", "https://a.com/en", true},
		{"https://a.com/en#frag", "", false},
		{"https://a.com/?", "", false},
		// A bare '#' has an empty fragment but still swallows an appended path.
		{"https://a.com/en#", "", false},
		{"https://a.com#", "", false},
		// Origins normalize like plain mode; the path prefix is preserved.
		{"https://EXAMPLE.com:443/en", "https://example.com/en", true},
		{"https://Example.COM/en/", "https://example.com/en", true},
		{"http://EXAMPLE.com:80/en", "http://example.com/en", true},
		{"https://EXAMPLE.com:8443/en", "https://example.com:8443/en", true},
		{"https://EXAMPLE.com:443/EN", "https://example.com/EN", true},
	}
	for _, c := range cases {
		got, ok := cleanTemplateBase(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("cleanTemplateBase(%q) = %q,%v want %q,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestBuildRequestTemplateBaseRules(t *testing.T) {
	// Trailing slash in the template must not double the path separator.
	a := newApp()
	a.configs = a.configs[:2]
	a.template = "https://{host}/{lang}/"
	a.configs[0].vars = "host=a.com, lang=en"
	a.configs[0].url = "/shop"
	a.configs[1].vars = "host=b.com, lang=de"
	req, err := a.buildRequest()
	if err != nil {
		t.Fatalf("trailing slash: %v", err)
	}
	if req.pages[0].url != "https://a.com/en/shop" || req.pages[0].base != "https://a.com/en" {
		t.Errorf("trailing slash page0 = %q base %q", req.pages[0].url, req.pages[0].base)
	}
	if got := mapNavigation(req.pages[0].base, req.pages[1].base, "https://a.com/en/step2"); got != "https://b.com/de/step2" {
		t.Errorf("trailing slash follow = %q", got)
	}

	// Fragments and a bare query delimiter are rejected.
	for _, tmpl := range []string{"https://{host}/?", "https://{host}/{lang}#x"} {
		a := newApp()
		a.configs = a.configs[:2]
		a.template = tmpl
		a.configs[0].vars = "host=a.com, lang=en"
		a.configs[1].vars = "host=b.com, lang=de"
		if _, err := a.buildRequest(); err == nil || !strings.Contains(err.Error(), "模板基址") {
			t.Errorf("template %q: want query/fragment rejection, got %v", tmpl, err)
		}
	}

	// Invalid assembled URL (bad path escape) is rejected even with a valid base.
	a = newApp()
	a.configs = a.configs[:2]
	a.template = "https://{host}/{lang}"
	a.configs[0].vars = "host=a.com, lang=en"
	a.configs[0].url = "/shop%zz"
	a.configs[1].vars = "host=b.com, lang=de"
	if _, err := a.buildRequest(); err == nil || !strings.Contains(err.Error(), "URL 无效") {
		t.Errorf("want assembled-URL validation error for bad path escape, got %v", err)
	}
}

func TestTemplatePreviewMatchesBaseRules(t *testing.T) {
	a := newApp()
	a.template = "https://{host}/{lang}/"
	cfg := &pageConfig{vars: "host=a.com, lang=en", url: "/shop"}
	if got := a.templatePreview(cfg); got != "https://a.com/en/shop" {
		t.Errorf("trailing-slash preview = %q", got)
	}
	a.template = "https://{host}/?lang={lang}"
	if got := a.templatePreview(cfg); got != "https://a.com/shop?lang=en" {
		t.Errorf("query-base preview = %q", got)
	}
}

func TestBuildRequestTemplateQuery(t *testing.T) {
	a := newApp()
	a.configs = a.configs[:2]
	a.template = "https://{host}/?lang={lang}"
	a.configs[0].vars = "host=example.com, lang=0"
	a.configs[0].url = "/shop?page=1"
	a.configs[1].vars = "host=example.com, lang=2"

	req, err := a.buildRequest()
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	if req.pages[0].base != "https://example.com?lang=0" ||
		req.pages[0].url != "https://example.com/shop?lang=0&page=1" {
		t.Errorf("primary = %+v", req.pages[0])
	}
	if req.pages[1].base != "https://example.com?lang=2" ||
		req.pages[1].url != "https://example.com/?lang=2" {
		t.Errorf("follower = %+v", req.pages[1])
	}
	if got := mapNavigation(req.pages[0].base, req.pages[1].base, "https://example.com/home?page=3&lang=0"); got != "https://example.com/home?page=3&lang=2" {
		t.Errorf("query template follow = %q", got)
	}
	if got := mapNavigation(req.pages[0].base, req.pages[1].base, "https://example.com/home"); got != "https://example.com/home?lang=2" {
		t.Errorf("query template follow after redirect = %q", got)
	}
}

func TestAppendTemplatePath(t *testing.T) {
	cases := []struct{ base, path, want string }{
		{"https://a.com?lang=0", "", "https://a.com/?lang=0"},
		{"https://a.com?lang=0", "/shop?page=1", "https://a.com/shop?lang=0&page=1"},
		{"https://a.com/en?lang=0", "shop", "https://a.com/en/shop?lang=0"},
		{"https://a.com?lang=0", "?page=1", "https://a.com/?lang=0&page=1"},
		{"https://a.com?lang=0", "/shop#top", "https://a.com/shop?lang=0#top"},
		// A path query overrides the template value for the initial URL.
		{"https://a.com?lang=0", "/shop?lang=9", "https://a.com/shop?lang=9"},
		{"https://a.com", "/shop?page=1", "https://a.com/shop?page=1"},
	}
	for _, c := range cases {
		got, err := appendTemplatePath(c.base, c.path)
		if err != nil || got != c.want {
			t.Errorf("appendTemplatePath(%q, %q) = %q, %v; want %q", c.base, c.path, got, err, c.want)
		}
	}
}

func TestMigrateURLIntoTemplate(t *testing.T) {
	cases := []struct {
		tmpl, raw    string
		wantVars     string
		wantPath     string
		wantOK       bool
		wantFinalURL string
	}{
		{"http://127.0.0.1:18088/{lang}/", "http://127.0.0.1:18088/en-us/", "lang=en-us", "/", true, "http://127.0.0.1:18088/en-us/"},
		{"https://{host}/{lang}", "https://a.com/en/shop?x=1", "host=a.com, lang=en", "/shop?x=1", true, "https://a.com/en/shop?x=1"},
		{"https://{host}/?lang={lang}", "https://a.com/?lang=en&x=1", "host=a.com, lang=en", "/?x=1", true, "https://a.com/?lang=en&x=1"},
		{"https://{host}/{lang}", "https://other.com/en", "host=other.com, lang=en", "", true, "https://other.com/en/"},
		{"https://{host}/{lang}", "https://a.com/en/extra", "host=a.com, lang=en", "/extra", true, "https://a.com/en/extra"},
	}
	for _, c := range cases {
		vars, path, ok := migrateURLIntoTemplate(c.tmpl, c.raw)
		if ok != c.wantOK || vars != c.wantVars || path != c.wantPath {
			t.Errorf("migrate(%q, %q) = %q, %q, %v; want %q, %q, %v", c.tmpl, c.raw, vars, path, ok, c.wantVars, c.wantPath, c.wantOK)
			continue
		}
		if !ok {
			continue
		}
		parsed, bad := parseVars(vars)
		if bad != "" {
			t.Fatalf("parseVars(%q) bad=%q", vars, bad)
		}
		rendered, missing := renderTemplate(c.tmpl, parsed)
		if len(missing) > 0 {
			t.Fatalf("renderTemplate missing %v", missing)
		}
		base, valid := cleanTemplateBase(rendered)
		if !valid {
			t.Fatalf("cleanTemplateBase(%q) invalid", rendered)
		}
		final, err := appendTemplatePath(base, path)
		if err != nil || final != c.wantFinalURL {
			t.Errorf("appendTemplatePath(%q, %q) = %q, %v; want %q", base, path, final, err, c.wantFinalURL)
		}
	}
}

func TestMigrateConfigsIntoTemplate(t *testing.T) {
	a := newApp()
	a.template = "http://127.0.0.1:18088/{lang}/"
	a.configs = []*pageConfig{
		{id: "c1", url: "http://127.0.0.1:18088/en-us/"},
		{id: "c2", url: "http://127.0.0.1:18088/zh-cn/"},
		{id: "c3", url: "/already/a/path"},
	}
	if !a.migrateConfigsIntoTemplate() {
		t.Fatal("expected migration to change matching absolute URLs")
	}
	if a.configs[0].vars != "lang=en-us" || a.configs[0].url != "/" {
		t.Fatalf("config 0 = %q / %q", a.configs[0].vars, a.configs[0].url)
	}
	if a.configs[1].vars != "lang=zh-cn" || a.configs[1].url != "/" {
		t.Fatalf("config 1 = %q / %q", a.configs[1].vars, a.configs[1].url)
	}
	if a.configs[2].url != "/already/a/path" {
		t.Fatalf("already-path row changed: %q", a.configs[2].url)
	}
	if a.migrateConfigsIntoTemplate() {
		t.Fatal("second migration should be a no-op")
	}
	a.configs = a.configs[:2]
	req, err := a.buildRequest()
	if err != nil {
		t.Fatalf("buildRequest after migration: %v", err)
	}
	if req.pages[0].url != "http://127.0.0.1:18088/en-us/" || req.pages[1].url != "http://127.0.0.1:18088/zh-cn/" {
		t.Fatalf("resolved URLs = %q / %q", req.pages[0].url, req.pages[1].url)
	}
}

func TestBuildRequestTemplateRejectsFullURLInPath(t *testing.T) {
	a := newApp()
	a.template = "http://127.0.0.1:18088/{lang}/"
	a.configs[0].vars = "lang=en-us"
	a.configs[0].url = "http://127.0.0.1:18088/en-us/"
	if _, err := a.buildRequest(); err == nil || !strings.Contains(err.Error(), "路径") {
		t.Fatalf("buildRequest error = %v, want template path error", err)
	}
}

func TestMigrateURLTemplateSchemeCaseInsensitive(t *testing.T) {
	vars, path, ok := migrateURLIntoTemplate("https://{host}/{lang}", "HTTPS://Example.COM/en/")
	if !ok || vars != "host=Example.COM, lang=en" || path != "/" {
		t.Fatalf("migrate uppercase scheme = %q, %q, %v", vars, path, ok)
	}
}
