package main

import (
	"net/url"
	"sort"
	"strings"
)

type bulkVariantKind string

const (
	variantsLocalePath bulkVariantKind = "locale-path"
	variantsPath       bulkVariantKind = "path"
	variantsQuery      bulkVariantKind = "query"
	variantsHost       bulkVariantKind = "host"
)

// bulkVariantHint describes the shared pattern detected in a pasted URL list.
// Values and Names are in the same order as the pasted lines.
type bulkVariantHint struct {
	Kind   bulkVariantKind
	Key    string // query key for query variants, or the differing path segment
	Values []string
	Names  []string
}

// detectBulkVariants finds the common multi-locale / multi-environment pattern
// in a pasted URL list so the bulk editor can preview friendly page names
// before generating rows. It is deliberately conservative: a hint is returned
// only when every line parses and shares the same origin/path/query shape.
func detectBulkVariants(lines []string) (bulkVariantHint, bool) {
	if len(lines) < 2 {
		return bulkVariantHint{}, false
	}
	urls := make([]*url.URL, len(lines))
	for i, line := range lines {
		u, err := url.Parse(line)
		if err != nil || u.Host == "" {
			return bulkVariantHint{}, false
		}
		urls[i] = u
	}
	first := urls[0]
	sameOrigin := true
	for _, u := range urls[1:] {
		if !strings.EqualFold(u.Scheme, first.Scheme) || !strings.EqualFold(u.Host, first.Host) {
			sameOrigin = false
			break
		}
	}

	if sameOrigin {
		// Path variants: same segment count with one or more differing segments.
		segLists := make([][]string, len(urls))
		sameShape := true
		for i, u := range urls {
			segLists[i] = splitPathSegments(u)
			if i > 0 && len(segLists[i]) != len(segLists[0]) {
				sameShape = false
			}
		}
		if sameShape && len(segLists[0]) > 0 {
			for idx := range segLists[0] {
				vals, distinct := segmentValues(segLists, idx)
				if len(distinct) < 2 {
					continue
				}
				// Prefer a clean differing segment; fall back to the first one.
				if len(distinct) == len(lines) {
					kind := variantsPath
					if idx == 0 && allLocales(vals) {
						kind = variantsLocalePath
					}
					hint := bulkVariantHint{Kind: kind, Key: "segment", Values: vals}
					hint.Names = make([]string, len(lines))
					for i := range lines {
						if kind == variantsLocalePath {
							hint.Names[i] = vals[i]
						} else {
							hint.Names[i] = defaultPageName(lines[i])
						}
					}
					return hint, true
				}
			}
		}

		// Query variants: same path, at least one query key changes across lines.
		samePath := true
		for _, u := range urls[1:] {
			if !sameNormalizedPath(first, u) {
				samePath = false
				break
			}
		}
		if samePath {
			keys := orderedQueryKeys(urls)
			keys = preferVariantKeys(keys)
			for _, key := range keys {
				vals := make([]string, len(urls))
				distinct := map[string]bool{}
				allPresent := true
				for i, u := range urls {
					vals[i] = u.Query().Get(key)
					if vals[i] == "" {
						allPresent = false
					}
					distinct[vals[i]] = true
				}
				if !allPresent || len(distinct) < 2 {
					continue
				}
				hint := bulkVariantHint{Kind: variantsQuery, Key: key, Values: vals}
				hint.Names = queryVariantNames(lines, vals)
				return hint, true
			}
		}
		return bulkVariantHint{}, false
	}

	// Host variants: different origins, same path and query shape.
	samePath := true
	sameQuery := true
	for _, u := range urls[1:] {
		if !sameNormalizedPath(first, u) {
			samePath = false
		}
		if u.RawQuery != first.RawQuery {
			sameQuery = false
		}
	}
	if samePath && sameQuery {
		vals := make([]string, len(urls))
		names := make([]string, len(lines))
		distinct := map[string]bool{}
		for i, u := range urls {
			vals[i] = u.Host
			names[i] = defaultPageName(lines[i])
			distinct[strings.ToLower(u.Host)] = true
		}
		if len(distinct) >= 2 {
			return bulkVariantHint{Kind: variantsHost, Key: "host", Values: vals, Names: names}, true
		}
	}
	return bulkVariantHint{}, false
}

func splitPathSegments(u *url.URL) []string {
	trimmed := strings.Trim(u.Path, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func segmentValues(segLists [][]string, idx int) ([]string, map[string]bool) {
	vals := make([]string, len(segLists))
	distinct := map[string]bool{}
	for i, segs := range segLists {
		if idx >= len(segs) {
			return nil, nil
		}
		vals[i] = segs[idx]
		if vals[i] != "" {
			distinct[vals[i]] = true
		}
	}
	return vals, distinct
}

func allLocales(vals []string) bool {
	for _, v := range vals {
		if !looksLikeLocale(v) {
			return false
		}
	}
	return true
}

func sameNormalizedPath(a, b *url.URL) bool {
	return strings.TrimRight(a.EscapedPath(), "/") == strings.TrimRight(b.EscapedPath(), "/")
}

// orderedQueryKeys returns query keys in first-seen order across the URLs.
func orderedQueryKeys(urls []*url.URL) []string {
	seen := map[string]bool{}
	var keys []string
	for _, u := range urls {
		raw := u.RawQuery
		for _, pair := range strings.Split(raw, "&") {
			if pair == "" {
				continue
			}
			key := pair
			if i := strings.IndexByte(pair, '='); i >= 0 {
				key = pair[:i]
			}
			if decoded, err := url.QueryUnescape(key); err == nil {
				key = decoded
			}
			if key != "" && !seen[key] {
				seen[key] = true
				keys = append(keys, key)
			}
		}
	}
	return keys
}

var preferredVariantKeys = []string{"lang", "language", "locale", "hl", "lc", "region", "env", "environment", "version", "v"}

func preferVariantKeys(keys []string) []string {
	rank := map[string]int{}
	for i, k := range preferredVariantKeys {
		rank[k] = i + 1
	}
	out := append([]string(nil), keys...)
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := rank[strings.ToLower(out[i])], rank[strings.ToLower(out[j])]
		if ri == 0 {
			ri = 1 << 30
		}
		if rj == 0 {
			rj = 1 << 30
		}
		return ri < rj
	})
	return out
}

func queryVariantNames(lines, vals []string) []string {
	names := make([]string, len(lines))
	distinct := map[string]bool{}
	usable := true
	for _, v := range vals {
		if v == "" || len(v) > 32 || strings.ContainsAny(v, `/\`) {
			usable = false
			break
		}
		distinct[v] = true
	}
	if usable && len(distinct) == len(vals) {
		copy(names, vals)
		return names
	}
	for i := range lines {
		names[i] = defaultPageName(lines[i])
	}
	return names
}
