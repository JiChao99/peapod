package main

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// placeholderRe matches a {name} token in a URL template.
var placeholderRe = regexp.MustCompile(`\{([a-zA-Z_][a-zA-Z0-9_]*)\}`)

// migrateURLIntoTemplate turns an existing absolute page URL into a template
// variable list plus the optional path suffix when the URL matches the
// template. It lets entering a template on an already-filled setup rewrite
// each page instead of leaving a full URL in the path field, which would be
// appended to the rendered template as a broken path.
func migrateURLIntoTemplate(tmpl, rawURL string) (varsText, path string, ok bool) {
	rawURL = strings.TrimSpace(rawURL)
	if tmpl == "" || rawURL == "" {
		return "", "", false
	}
	// Scheme matching is case-insensitive in URLs; normalize an uppercase
	// HTTP(S) scheme so it still matches a lowercase template literal.
	if i := strings.Index(rawURL, "://"); i > 0 {
		rawURL = strings.ToLower(rawURL[:i]) + rawURL[i:]
	}
	locs := placeholderRe.FindAllStringSubmatchIndex(tmpl, -1)
	if len(locs) == 0 {
		return "", "", false
	}
	var pat strings.Builder
	pat.WriteString("^")
	names := make([]string, 0, len(locs))
	last := 0
	for _, loc := range locs {
		pat.WriteString(regexp.QuoteMeta(tmpl[last:loc[0]]))
		name := tmpl[loc[2]:loc[3]]
		names = append(names, name)
		pat.WriteString(`([^/?#&]+)`)
		last = loc[1]
	}
	pat.WriteString(regexp.QuoteMeta(tmpl[last:]))
	re, err := regexp.Compile(pat.String())
	if err != nil {
		return "", "", false
	}
	m := re.FindStringSubmatch(rawURL)
	if m == nil {
		return "", "", false
	}
	vars := map[string]string{}
	order := make([]string, 0, len(names))
	for i, name := range names {
		value := m[i+1]
		if prev, exists := vars[name]; exists {
			if prev != value {
				return "", "", false
			}
			continue
		}
		vars[name] = value
		order = append(order, name)
	}
	rendered, missing := renderTemplate(tmpl, vars)
	if len(missing) > 0 {
		return "", "", false
	}
	clean, valid := cleanTemplateBase(rendered)
	if !valid {
		return "", "", false
	}
	baseURL, err := url.Parse(clean)
	if err != nil {
		return "", "", false
	}
	raw, err := url.Parse(rawURL)
	if err != nil {
		return "", "", false
	}
	basePath := strings.TrimRight(baseURL.EscapedPath(), "/")
	rawPath := raw.EscapedPath()
	suffix := rawPath
	if basePath != "" {
		switch {
		case rawPath == basePath:
			suffix = ""
		case strings.HasPrefix(rawPath, basePath+"/"):
			suffix = rawPath[len(basePath):]
		default:
			return "", "", false
		}
	}
	if raw.RawQuery != "" && raw.RawQuery != baseURL.RawQuery {
		// Preserve only query parameters that are not already represented by
		// the rendered template base; the template's own query stays in base.
		baseQ, baseErr := url.ParseQuery(baseURL.RawQuery)
		rawQ, rawErr := url.ParseQuery(raw.RawQuery)
		extra := url.Values{}
		if baseErr == nil && rawErr == nil {
			for key, values := range rawQ {
				if baseValues, exists := baseQ[key]; exists && slices.Equal(baseValues, values) {
					continue
				}
				extra[key] = values
			}
		} else {
			extra = rawQ
		}
		if len(extra) > 0 {
			if suffix == "" {
				suffix = "/"
			}
			suffix += "?" + extra.Encode()
		}
	}
	if raw.Fragment != "" {
		suffix += "#" + raw.EscapedFragment()
	}
	parts := make([]string, 0, len(order))
	for _, name := range order {
		parts = append(parts, name+"="+vars[name])
	}
	return strings.Join(parts, ", "), suffix, true
}

// migrateConfigsIntoTemplate converts absolute page URLs that match the active
// template in place. It is main-thread only and returns true when any row was
// rewritten so the panel can confirm the migration with a notice.
func (a *app) migrateConfigsIntoTemplate() bool {
	tmpl := strings.TrimSpace(a.template)
	if tmpl == "" {
		return false
	}
	changed := false
	for _, cfg := range a.configs {
		raw := strings.TrimSpace(cfg.url)
		lower := strings.ToLower(raw)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
			continue
		}
		vars, path, ok := migrateURLIntoTemplate(tmpl, raw)
		if !ok {
			continue
		}
		cfg.vars = vars
		cfg.url = path
		changed = true
	}
	return changed
}

// parseVars reads "host=a, lang=en" assignments. It returns the offending
// token (empty when well-formed) so the caller can localize the error.
func parseVars(s string) (map[string]string, string) {
	vars := map[string]string{}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' }) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" {
			return nil, part
		}
		vars[k] = v
	}
	return vars, ""
}

// renderTemplate substitutes {name} placeholders from vars and returns any
// placeholder names left without a value.
func renderTemplate(t string, vars map[string]string) (string, []string) {
	var missing []string
	out := placeholderRe.ReplaceAllStringFunc(t, func(m string) string {
		name := placeholderRe.FindStringSubmatch(m)[1]
		if v, ok := vars[name]; ok {
			return v
		}
		missing = append(missing, name)
		return m
	})
	return out, missing
}

// cleanTemplateBase normalizes a rendered variant base. Query values are kept
// as per-page variants; fragments and a bare '?' are rejected. It trims
// trailing slashes so appending a path never doubles a slash. The origin is
// normalized like plain mode (originOf), while the template's path prefix and
// query are preserved.
func cleanTemplateBase(base string) (string, bool) {
	u, err := url.Parse(base)
	if err != nil || u.ForceQuery || u.Fragment != "" || strings.Contains(base, "#") {
		return "", false
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	clean := originOf(base) + path
	if u.RawQuery != "" {
		clean += "?" + u.RawQuery
	}
	return clean, true
}

// appendTemplatePath appends a page's optional path to the rendered template
// base. Query values from the page path supplement or override template values.
func appendTemplatePath(base, path string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	path = strings.TrimSpace(path)
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	suffix, err := url.Parse(path)
	if err != nil {
		return "", err
	}

	escapedPath := strings.TrimRight(u.EscapedPath(), "/") + suffix.EscapedPath()
	decodedPath, err := url.PathUnescape(escapedPath)
	if err != nil {
		return "", err
	}
	u.Path = decodedPath
	u.RawPath = escapedPath

	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", err
	}
	pathQuery, err := url.ParseQuery(suffix.RawQuery)
	if err != nil {
		return "", err
	}
	for key, values := range pathQuery {
		query[key] = values
	}
	u.RawQuery = query.Encode()
	u.ForceQuery = u.RawQuery == "" && suffix.ForceQuery
	u.Fragment = suffix.Fragment
	u.RawFragment = suffix.RawFragment
	return u.String(), nil
}
