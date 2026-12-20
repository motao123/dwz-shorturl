package pkg

import (
	"net/url"
	"strings"
)

// AppendForwardQuery merges a visitor's query parameters into a redirect
// target (v1.19 "查询参数透传"). Parameters already present on the target win;
// only keys the target does not define are appended. Malformed targets or
// queries are returned unchanged so the redirect never breaks.
//
// The PHP do.php path mirrors this in append_forward_query() (excluding its
// routing parameter uid).
func AppendForwardQuery(target, rawQuery string) string {
	rawQuery = strings.TrimPrefix(strings.TrimSpace(rawQuery), "?")
	if rawQuery == "" {
		return target
	}
	parsed, err := url.Parse(target)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return target
	}
	incoming, err := url.ParseQuery(rawQuery)
	if err != nil || len(incoming) == 0 {
		return target
	}
	existing := parsed.Query()
	added := false
	for key, vals := range incoming {
		if key == "" {
			continue
		}
		if _, exists := existing[key]; exists {
			continue
		}
		existing[key] = vals
		added = true
	}
	if !added {
		return target
	}
	parsed.RawQuery = existing.Encode()
	return parsed.String()
}
