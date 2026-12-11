package pkg

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Deep content inspection for violation detection. The synchronous CheckURLViolation
// only looks at the URL itself, which means a clean-looking domain serving a
// gambling/phishing page passes unnoticed. This scanner fetches the page through
// the SSRF-safe client (private hosts and metadata addresses are rejected at the
// dial layer, redirects are re-validated) and keyword-scans its visible text.
//
// A match is reported for human review; it never auto-blocks a link on its own,
// because "博彩" on an anti-fraud article is a false positive. The operator
// decides in the review queue.

const (
	deepScanMaxBody = 256 * 1024
	deepScanTimeout = 6 * time.Second
)

var (
	// Go's regexp engine has no backreferences, so each hidden tag gets its own
	// pattern instead of one regex with a \1 group.
	deepScanHiddenTags = []*regexp.Regexp{
		regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>`),
		regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style>`),
		regexp.MustCompile(`(?is)<noscript\b[^>]*>.*?</noscript>`),
		regexp.MustCompile(`(?is)<svg\b[^>]*>.*?</svg>`),
		regexp.MustCompile(`(?is)<template\b[^>]*>.*?</template>`),
	}
	deepScanAnyTag = regexp.MustCompile(`(?s)<[^>]+>`)
	deepScanSpace  = regexp.MustCompile(`\s+`)
)

// DeepScanResult holds the observable outcome of one page scan.
type DeepScanResult struct {
	// Keyword is the matched blacklist entry (lower-cased) when Matched is true.
	Keyword string
	// Text is the extracted visible text, truncated to deepScanMaxBody. Kept for
	// diagnostics and for tests; it is not persisted (would leak page content).
	Text string
}

// ScanPageBody fetches rawURL with the production SSRF-safe client and matches
// its visible text against keywords. Callers that need to inject a client (tests,
// internal services) should use ScanPageBodyWithClient.
func ScanPageBody(rawURL string, keywords []string) (DeepScanResult, bool, error) {
	return ScanPageBodyWithClient(rawURL, keywords, NewSafeHTTPClient(deepScanTimeout))
}

// ScanPageBodyWithClient is the injectable form of ScanPageBody.
func ScanPageBodyWithClient(rawURL string, keywords []string, client *http.Client) (DeepScanResult, bool, error) {
	var res DeepScanResult
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return res, false, fmt.Errorf("invalid target url")
	}
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return res, false, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; dwz-shorturl-violation-scanner/1.0)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")

	resp, err := client.Do(req)
	if err != nil {
		return res, false, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, deepScanMaxBody))
	if err != nil {
		return res, false, err
	}
	res.Text = VisiblePageText(body)

	lower := strings.ToLower(res.Text)
	for _, kw := range keywords {
		k := strings.ToLower(strings.TrimSpace(kw))
		if k != "" && strings.Contains(lower, k) {
			res.Keyword = k
			return res, true, nil
		}
	}
	return res, false, nil
}

// ScanPageBodyWithSharedRules uses the shared rule file (same source of truth
// as the synchronous URL check and the PHP frontend).
func ScanPageBodyWithSharedRules(rawURL string) (DeepScanResult, bool, error) {
	return ScanPageBody(rawURL, BlockedKeywords())
}

// VisiblePageText strips markup, scripts and styles from an HTML body so that
// keyword matching sees what a visitor reads rather than hidden attributes or
// JS source. Exported for tests.
func VisiblePageText(body []byte) string {
	s := string(body)
	for _, re := range deepScanHiddenTags {
		s = re.ReplaceAllString(s, " ")
	}
	s = deepScanAnyTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = deepScanSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}
