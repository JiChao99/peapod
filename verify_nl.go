package main

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	nlClauseSplitRe = regexp.MustCompile(`(?i)\s*(?:而且|并且|同时|且|；|;|\n|\band\b)\s*`)
	nlURLRe         = regexp.MustCompile(`(?i)^(?:url|地址|链接|href)\s*(?:应|应该|需要|should|must)?\s*(不包含|does not contain|not contains|not contain|包含|contains|等于|equals|为|是)\s*(.+)$`)
	nlDOMRe         = regexp.MustCompile(`(?i)^(?:元素|选择器|dom|selector)\s+(.+?)\s*(可见|存在|visible|exists)$`)
	nlTextSelRe     = regexp.MustCompile(`(?i)^(?:元素|选择器|selector)\s+(.+?)\s*(?:的?文本|text)?\s*(不包含|does not contain|not contains|not contain|包含|contains|等于|equals)\s*(.+)$`)
	nlHTTPStatusRe  = regexp.MustCompile(`(?i)(?:状态码|status(?:\s*code)?|http)\s*(?:应|应该|需要|为|是|=|equals|\s)*\s*(\d{3})(?:\D|$)`)
	nlHTTPAnyRe     = regexp.MustCompile(`(?i)(?:状态码|status(?:\s*code)?|http)`)
)

func nlTrimValue(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, "。.!！")
	for _, pair := range [][2]string{{`"`, `"`}, {"'", "'"}, {"`", "`"}, {"“", "”"}, {"‘", "’"}} {
		if len(s) >= len(pair[0])+len(pair[1]) && strings.HasPrefix(s, pair[0]) && strings.HasSuffix(s, pair[1]) {
			s = strings.TrimSpace(s[len(pair[0]) : len(s)-len(pair[1])])
			break
		}
	}
	return s
}

func nlTrimClause(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "，,。.")
	for _, prefix := range []string{"当前页面", "本页面", "页面", "the page", "page"} {
		if nlHasPrefixFold(s, prefix) {
			s = strings.TrimSpace(s[len(prefix):])
			s = strings.TrimLeft(s, " :：")
			break
		}
	}
	for _, prefix := range []string{"应该", "应当", "需要", "应", "must", "should"} {
		if nlHasPrefixFold(s, prefix) {
			s = strings.TrimSpace(s[len(prefix):])
			break
		}
	}
	return strings.TrimSpace(s)
}

// nlHasPrefixFold reports whether s starts with prefix, ignoring case, while
// requiring the prefix to occupy the same byte length in s. Comparing the
// original bytes with EqualFold (instead of testing and slicing s with offsets
// derived from strings.ToLower(s)) keeps the slice bounds valid when Unicode
// lowercasing changes byte lengths.
func nlHasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// nlIndexFold returns the byte index of the first case-insensitive occurrence
// of marker in s, or -1. The offset always indexes the original s, so slicing
// s at it is safe even when Unicode lowercasing would change byte lengths.
func nlIndexFold(s, marker string) int {
	n := len(marker)
	if n == 0 {
		return 0
	}
	for i := 0; i+n <= len(s); {
		if strings.EqualFold(s[i:i+n], marker) {
			return i
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return -1
}

func nlTextOperator(op string) string {
	op = strings.ToLower(strings.TrimSpace(op))
	switch {
	case strings.Contains(op, "不包含"), strings.Contains(op, "not contain"), strings.Contains(op, "does not contain"):
		return "not_contains"
	case strings.Contains(op, "等于"), strings.Contains(op, "equal"), op == "==":
		return "equals"
	default:
		return "contains"
	}
}

// parseVerificationNL converts a short natural-language sentence (Chinese or
// English) into the existing bounded verification checks. It returns the first
// unrecognized clause so the UI can point at it instead of silently dropping it.
func parseVerificationNL(text string) ([]verificationCheck, string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, ""
	}
	parts := nlClauseSplitRe.Split(text, -1)
	var checks []verificationCheck
	for _, raw := range parts {
		clause := nlTrimClause(raw)
		if clause == "" {
			continue
		}
		lower := strings.ToLower(clause)

		// Console clean.
		if (strings.Contains(lower, "console") || strings.Contains(lower, "控制台")) &&
			(strings.Contains(lower, "无错误") || strings.Contains(lower, "没有错误") || strings.Contains(lower, "无错误") ||
				strings.Contains(lower, "clean") || strings.Contains(lower, "no error") || strings.Contains(lower, "无 ") || strings.HasSuffix(lower, "无")) {
			checks = append(checks, verificationCheck{Kind: "console", Operator: "clean"})
			continue
		}
		// URL assertions (before HTTP so a URL value containing "http" is not
		// mistaken for an HTTP-status assertion).
		if m := nlURLRe.FindStringSubmatch(clause); len(m) == 3 {
			value := nlTrimValue(m[2])
			if value != "" {
				checks = append(checks, verificationCheck{Kind: "url", Operator: nlTextOperator(m[1]), Value: value})
				continue
			}
		}
		// HTTP status.
		if m := nlHTTPStatusRe.FindStringSubmatch(clause); len(m) == 2 {
			checks = append(checks, verificationCheck{Kind: "http", Operator: "equals", Value: m[1]})
			continue
		}
		if nlHTTPAnyRe.MatchString(clause) && (strings.Contains(lower, "2xx") || strings.Contains(lower, "成功") || strings.Contains(lower, "success") || strings.Contains(lower, "ok")) {
			checks = append(checks, verificationCheck{Kind: "http", Operator: "success"})
			continue
		}
		// DOM visibility/existence.
		if m := nlDOMRe.FindStringSubmatch(clause); len(m) == 3 {
			selector := strings.TrimSpace(m[1])
			op := "visible"
			if strings.EqualFold(m[2], "存在") || strings.EqualFold(m[2], "exists") {
				op = "exists"
			}
			if selector != "" {
				checks = append(checks, verificationCheck{Kind: "dom", Selector: selector, Operator: op})
				continue
			}
		}
		// Text scoped to a selector.
		if m := nlTextSelRe.FindStringSubmatch(clause); len(m) == 4 {
			value := nlTrimValue(m[3])
			if value != "" {
				checks = append(checks, verificationCheck{Kind: "text", Selector: strings.TrimSpace(m[1]), Operator: nlTextOperator(m[2]), Value: value})
				continue
			}
		}
		// General body text: contains / not contains / equals. Accept markers in
		// Chinese and English, including the common "页面应包含 …" phrasing.
		textOps := []struct {
			marker string
			op     string
		}{
			{"不包含", "not_contains"}, {"not contains", "not_contains"}, {"does not contain", "not_contains"},
			{"等于", "equals"}, {"equals", "equals"}, {"==", "equals"},
			{"包含", "contains"}, {"contains", "contains"}, {"显示", "contains"}, {"shows", "contains"},
		}
		matched := false
		for _, candidate := range textOps {
			idx := nlIndexFold(clause, candidate.marker)
			if idx < 0 {
				continue
			}
			value := nlTrimValue(clause[idx+len(candidate.marker):])
			if value == "" {
				continue
			}
			checks = append(checks, verificationCheck{Kind: "text", Operator: candidate.op, Value: value})
			matched = true
			break
		}
		if matched {
			continue
		}
		return nil, strings.TrimSpace(raw)
	}
	return checks, ""
}
