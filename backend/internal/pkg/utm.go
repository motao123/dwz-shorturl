package pkg

import (
	"net/url"
	"strings"
	"unicode/utf8"
)

// UTMParams is the UTM snapshot captured from the final redirect target of a
// click (v1.39). Values are trimmed and capped at UTMMaxLen runes so a hostile
// target URL cannot bloat click_logs or the analytics response.
type UTMParams struct {
	Source   string
	Medium   string
	Campaign string
	Term     string
	Content  string
}

// UTMMaxLen is the maximum stored length (in runes) of each UTM value.
const UTMMaxLen = 128

func clipUTMValue(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if utf8.RuneCountInString(raw) <= UTMMaxLen {
		return raw
	}
	return string([]rune(raw)[:UTMMaxLen])
}

// ExtractUTMParams reads the five standard utm_* parameters from a final
// redirect target URL. It only inspects the target itself: visitor query
// parameters are not treated as UTM unless the link's forward_query option
// actually merged them into the target (in which case they are part of the
// final destination and are legitimately captured).
func ExtractUTMParams(rawTarget string) UTMParams {
	if strings.TrimSpace(rawTarget) == "" {
		return UTMParams{}
	}
	parsed, err := url.Parse(rawTarget)
	if err != nil {
		return UTMParams{}
	}
	q := parsed.Query()
	return UTMParams{
		Source:   clipUTMValue(q.Get("utm_source")),
		Medium:   clipUTMValue(q.Get("utm_medium")),
		Campaign: clipUTMValue(q.Get("utm_campaign")),
		Term:     clipUTMValue(q.Get("utm_term")),
		Content:  clipUTMValue(q.Get("utm_content")),
	}
}

// HasAny reports whether at least one UTM parameter was captured.
func (u UTMParams) HasAny() bool {
	return u.Source != "" || u.Medium != "" || u.Campaign != "" || u.Term != "" || u.Content != ""
}
