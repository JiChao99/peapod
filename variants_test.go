package main

import (
	"reflect"
	"testing"
)

func TestDetectBulkVariantsLocalePath(t *testing.T) {
	lines := []string{
		"https://example.com/en-us/docs",
		"https://example.com/zh-cn/docs",
		"https://example.com/ja-jp/docs",
	}
	hint, ok := detectBulkVariants(lines)
	if !ok {
		t.Fatal("locale path variants were not detected")
	}
	if hint.Kind != variantsLocalePath || hint.Key != "segment" {
		t.Fatalf("hint = %+v, want locale-path segment", hint)
	}
	wantValues := []string{"en-us", "zh-cn", "ja-jp"}
	if !reflect.DeepEqual(hint.Values, wantValues) {
		t.Errorf("values = %v, want %v", hint.Values, wantValues)
	}
	if !reflect.DeepEqual(hint.Names, wantValues) {
		t.Errorf("names = %v, want %v", hint.Names, wantValues)
	}
}

func TestDetectBulkVariantsQuery(t *testing.T) {
	lines := []string{
		"https://example.com/shop?lang=en",
		"https://example.com/shop?lang=zh",
		"https://example.com/shop?lang=ja",
	}
	hint, ok := detectBulkVariants(lines)
	if !ok {
		t.Fatal("query variants were not detected")
	}
	if hint.Kind != variantsQuery || hint.Key != "lang" {
		t.Fatalf("hint = %+v, want query lang", hint)
	}
	want := []string{"en", "zh", "ja"}
	if !reflect.DeepEqual(hint.Values, want) || !reflect.DeepEqual(hint.Names, want) {
		t.Errorf("values/names = %v / %v, want %v", hint.Values, hint.Names, want)
	}
}

func TestDetectBulkVariantsHost(t *testing.T) {
	lines := []string{
		"https://dev.example.com/checkout",
		"https://staging.example.com/checkout",
	}
	hint, ok := detectBulkVariants(lines)
	if !ok {
		t.Fatal("host variants were not detected")
	}
	if hint.Kind != variantsHost {
		t.Fatalf("kind = %q, want host", hint.Kind)
	}
	wantNames := []string{"dev.example.com/checkout", "staging.example.com/checkout"}
	if !reflect.DeepEqual(hint.Names, wantNames) {
		t.Errorf("names = %v, want %v", hint.Names, wantNames)
	}
}

func TestDetectBulkVariantsIgnoresUnknownShape(t *testing.T) {
	if _, ok := detectBulkVariants([]string{"https://example.com/a", "https://example.com/b/c"}); ok {
		t.Fatal("different path shapes should not be reported as a shared variant")
	}
	if _, ok := detectBulkVariants([]string{"https://example.com/a"}); ok {
		t.Fatal("a single URL is not a variant list")
	}
}

func TestBulkAddURLsQueryVariantNames(t *testing.T) {
	a := newApp()
	lines := []string{
		"https://example.com/shop?lang=en",
		"https://example.com/shop?lang=zh",
		"https://example.com/shop?lang=ja",
	}
	if _, err := a.bulkAddURLs(joinLines(lines)); err != nil {
		t.Fatalf("bulkAddURLs: %v", err)
	}
	want := []string{"en", "zh", "ja"}
	if len(a.configs) != len(want) {
		t.Fatalf("configs = %d, want %d", len(a.configs), len(want))
	}
	for i, name := range want {
		if a.configs[i].name != name {
			t.Errorf("page %d name = %q, want %q", i, a.configs[i].name, name)
		}
	}
}

func joinLines(lines []string) string {
	out := ""
	for i, line := range lines {
		if i > 0 {
			out += "\n"
		}
		out += line
	}
	return out
}
