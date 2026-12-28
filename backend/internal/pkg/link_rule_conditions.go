package pkg

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// v1.31 rule condition helpers: client OS / browser detection, referer host
// matching, region-name matching and local-time schedule evaluation. All
// helpers are pure and deterministic so the rule evaluator stays side-effect
// free and unit-testable.

// ruleOSValues lists the operating-system labels accepted by rule conditions.
var ruleOSValues = map[string]bool{
	"ios": true, "android": true, "windows": true, "macos": true,
	"linux": true, "harmonyos": true, "other": true,
}

// ruleBrowserValues lists the browser labels accepted by rule conditions.
// In-app browsers (wechat / weibo / qq / alipay / douyin / baidu) are checked
// before the general-purpose families so a WeChat WebView is never reported as
// plain Chrome or Safari.
var ruleBrowserValues = map[string]bool{
	"wechat": true, "weibo": true, "qq": true, "alipay": true, "douyin": true,
	"baidu": true, "chrome": true, "safari": true, "edge": true, "firefox": true,
	"opera": true, "ie": true, "other": true,
}

// DetectOS classifies a User-Agent into ios / android / windows / macos /
// linux / harmonyos / other. HarmonyOS and iOS are checked before Android and
// macOS because their WebViews commonly carry the legacy tokens too.
func DetectOS(ua string) string {
	lower := strings.ToLower(strings.TrimSpace(ua))
	if lower == "" {
		return "other"
	}
	switch {
	case strings.Contains(lower, "harmonyos"), strings.Contains(lower, "openharmony"), strings.Contains(lower, "arkweb"):
		return "harmonyos"
	case strings.Contains(lower, "iphone"), strings.Contains(lower, "ipad"), strings.Contains(lower, "ipod"):
		return "ios"
	case strings.Contains(lower, "android"):
		return "android"
	case strings.Contains(lower, "windows"):
		return "windows"
	case strings.Contains(lower, "mac os x"), strings.Contains(lower, "macintosh"), strings.Contains(lower, "macos"):
		return "macos"
	case strings.Contains(lower, "linux"), strings.Contains(lower, "x11"):
		return "linux"
	default:
		return "other"
	}
}

// DetectBrowser classifies a User-Agent into an in-app WebView label or a
// mainstream browser family. The order matters: Edge and Opera include the
// Chrome token, Chrome includes the Safari token, and in-app WebViews include
// both, so the most specific token wins.
func DetectBrowser(ua string) string {
	lower := strings.ToLower(strings.TrimSpace(ua))
	if lower == "" {
		return "other"
	}
	switch {
	case strings.Contains(lower, "micromessenger"):
		return "wechat"
	case strings.Contains(lower, "weibo"):
		return "weibo"
	case strings.Contains(lower, "alipayclient"), strings.Contains(lower, "alipay"):
		return "alipay"
	case strings.Contains(lower, "aweme"), strings.Contains(lower, "bytedancewebview"), strings.Contains(lower, "douyin"):
		return "douyin"
	case strings.Contains(lower, "baiduboxapp"), strings.Contains(lower, "baidubrowser"), strings.Contains(lower, "baidubox"):
		return "baidu"
	case strings.Contains(lower, "mqqbrowser"), strings.Contains(lower, "qq/"):
		return "qq"
	case strings.Contains(lower, "edg/"), strings.Contains(lower, "edga/"), strings.Contains(lower, "edgios/"), strings.Contains(lower, "edge/"):
		return "edge"
	case strings.Contains(lower, "opr/"), strings.Contains(lower, "opera/"):
		return "opera"
	case strings.Contains(lower, "firefox/"), strings.Contains(lower, "fxios"):
		return "firefox"
	case strings.Contains(lower, "chrome/"), strings.Contains(lower, "crios"), strings.Contains(lower, "chromium/"):
		return "chrome"
	case strings.Contains(lower, "safari/"):
		return "safari"
	case strings.Contains(lower, "msie "), strings.Contains(lower, "trident/"):
		return "ie"
	default:
		return "other"
	}
}

func normalizeRuleEnum(in []string, allowed map[string]bool, max int, label string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, raw := range in {
		v := strings.ToLower(strings.TrimSpace(raw))
		if v == "" {
			continue
		}
		if !allowed[v] {
			keys := make([]string, 0, len(allowed))
			for k := range allowed {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			return out, fmt.Errorf("不支持的%s：%s（可选 %s）", label, v, strings.Join(keys, " / "))
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if len(out) > max {
		return out, fmt.Errorf("%s条件最多 %d 个", label, max)
	}
	return out, nil
}

// refererHostRe validates a normalised host pattern (lowercase letters,
// digits, dots and hyphens; no leading/trailing dot or hyphen).
var refererHostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

var clockHHMMRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func validClockHHMM(s string) bool { return clockHHMMRe.MatchString(s) }

func parseHHMM(s string) (int, bool) {
	if !validClockHHMM(s) {
		return 0, false
	}
	h := int(s[0]-'0')*10 + int(s[1]-'0')
	m := int(s[3]-'0')*10 + int(s[4]-'0')
	return h*60 + m, true
}

func validDateYYYYMMDD(s string) bool {
	if len(s) != 10 {
		return false
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

// normalizeRefererPattern accepts a bare host ("baidu.com"), a wildcard host
// ("*.weixin.qq.com") or a full URL and returns the lowercase host suffix.
func normalizeRefererPattern(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	display := raw
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return "", fmt.Errorf("来源域名格式不正确：%s", display)
		}
		raw = u.Hostname()
	} else {
		if i := strings.IndexByte(raw, '/'); i >= 0 {
			raw = raw[:i]
		}
		if i := strings.IndexByte(raw, ':'); i >= 0 {
			raw = raw[:i]
		}
	}
	raw = strings.ToLower(strings.TrimSpace(raw))
	raw = strings.TrimPrefix(raw, "*.")
	if raw == "" || len(raw) > 253 || !refererHostRe.MatchString(raw) {
		return "", fmt.Errorf("来源域名格式不正确：%s（示例：baidu.com、*.weixin.qq.com）", display)
	}
	return raw, nil
}

func refererHost(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	if u, err := url.Parse(ref); err == nil && u.Hostname() != "" {
		return strings.ToLower(u.Hostname())
	}
	return strings.ToLower(ref)
}

// MatchReferer reports whether the HTTP Referer's host equals or is a subdomain
// of any configured pattern. An empty or unparseable referer never matches.
func MatchReferer(referer string, patterns []string) bool {
	host := refererHost(referer)
	if host == "" {
		return false
	}
	for _, p := range patterns {
		p = strings.ToLower(strings.TrimSpace(p))
		p = strings.TrimPrefix(p, "*.")
		if p == "" {
			continue
		}
		if host == p || strings.HasSuffix(host, "."+p) {
			return true
		}
	}
	return false
}

var regionSuffixes = []string{"特别行政区", "维吾尔自治区", "壮族自治区", "回族自治区", "自治区", "省", "市"}

// normalizeRegionName trims whitespace and common administrative suffixes so
// "广东省" / "广东" and "深圳市" / "深圳" compare as the same region.
func normalizeRegionName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	for _, suf := range regionSuffixes {
		if strings.HasSuffix(s, suf) && utf8.RuneCountInString(s) > utf8.RuneCountInString(suf) {
			s = strings.TrimSuffix(s, suf)
			break
		}
	}
	return strings.ToLower(strings.TrimSpace(s))
}

func matchRegionName(value string, wanted []string) bool {
	v := normalizeRegionName(value)
	if v == "" {
		return false
	}
	for _, w := range wanted {
		if normalizeRegionName(w) == v {
			return true
		}
	}
	return false
}

func normalizeRegionList(in []string, max int, label string) ([]string, error) {
	if len(in) > max {
		return nil, fmt.Errorf("%s条件最多 %d 个", label, max)
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if utf8.RuneCountInString(v) > 40 {
			return nil, fmt.Errorf("%s名称不能超过 40 个字符", label)
		}
		key := normalizeRegionName(v)
		if !seen[key] {
			seen[key] = true
			out = append(out, v)
		}
	}
	return out, nil
}

// matchSchedule evaluates the local-time predicates (weekdays / time_ranges /
// date_range). Callers only invoke it when at least one of them is configured.
func matchSchedule(c LinkRuleConditions, local time.Time) bool {
	if len(c.Weekdays) > 0 {
		wd := int(local.Weekday())
		found := false
		for _, v := range c.Weekdays {
			if v == wd {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if len(c.TimeRanges) > 0 {
		m := local.Hour()*60 + local.Minute()
		ok := false
		for _, tr := range c.TimeRanges {
			start, sok := parseHHMM(tr.Start)
			end, eok := parseHHMM(tr.End)
			if !sok || !eok {
				continue
			}
			if start <= end {
				if m >= start && m <= end {
					ok = true
					break
				}
			} else if m >= start || m <= end { // wraps across midnight
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if c.DateRange != nil {
		today := local.Format("2006-01-02")
		if c.DateRange.Start != "" && today < c.DateRange.Start {
			return false
		}
		if c.DateRange.End != "" && today > c.DateRange.End {
			return false
		}
	}
	return true
}
