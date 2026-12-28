package pkg

import (
	"errors"
	"fmt"
	"hash/crc32"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Conditional redirect rules (v1.16).
//
// A link may carry an ordered list of rules; each rule combines conditions
// (device / language / country / IP / query) with an action (single redirect
// or weighted A/B split). Evaluation is intentionally dependency-free and
// deterministic so the PHP redirect path (includes/link_rules.php) can mirror
// the exact same semantics. Both implementations are pinned to the shared
// contract cases in tests/contracts/redirect_rules_cases.json.

const (
	// LinkRuleActionRedirect sends the visitor to a single target URL.
	LinkRuleActionRedirect = "redirect"
	// LinkRuleActionAB splits visitors across weighted targets.
	LinkRuleActionAB = "ab"

	// LinkRuleMaxRulesPerLink bounds the rule set accepted for one link.
	LinkRuleMaxRulesPerLink = 20
	// LinkRuleMaxTargets bounds the weighted targets of one A/B rule.
	LinkRuleMaxTargets = 10

	linkRuleMaxPriority   = 1000
	linkRuleMaxURL        = 2048
	linkRuleMaxQuery      = 10
	linkRuleMaxIPs        = 50
	linkRuleMaxLangs      = 20
	linkRuleMaxCountry    = 50
	linkRuleMaxTimeRanges = 8
	linkRuleMaxReferers   = 20
	linkRuleMaxRegions    = 50
)

// LinkRuleQuery is one query-string predicate of a rule.
type LinkRuleQuery struct {
	Key   string `json:"key"`
	Op    string `json:"op"` // eq | ne | contains | present | absent
	Value string `json:"value,omitempty"`
}

// LinkRuleTimeRange is one local-time-of-day window (HH:MM, inclusive on both
// ends). start > end wraps across midnight (e.g. 22:00-06:00).
type LinkRuleTimeRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// LinkRuleDateRange is an inclusive calendar window (YYYY-MM-DD, server local
// time). Either bound may be empty.
type LinkRuleDateRange struct {
	Start string `json:"start,omitempty"`
	End   string `json:"end,omitempty"`
}

// LinkRuleConditions is the AND-ed condition set of a rule. Empty lists are
// ignored; a rule with no conditions at all is a catch-all fallback (useful
// as the last priority tier). v1.31 extends the original device / language /
// country / IP / query predicates with client OS / browser, schedule windows,
// referer hosts, province/city and time-of-day / date-range targeting.
type LinkRuleConditions struct {
	Devices    []string            `json:"devices,omitempty"`
	Languages  []string            `json:"languages,omitempty"`
	Countries  []string            `json:"countries,omitempty"`
	IPs        []string            `json:"ips,omitempty"`
	Query      []LinkRuleQuery     `json:"query,omitempty"`
	OS         []string            `json:"os,omitempty"`
	Browsers   []string            `json:"browsers,omitempty"`
	Weekdays   []int               `json:"weekdays,omitempty"`
	TimeRanges []LinkRuleTimeRange `json:"time_ranges,omitempty"`
	DateRange  *LinkRuleDateRange  `json:"date_range,omitempty"`
	Referers   []string            `json:"referers,omitempty"`
	Provinces  []string            `json:"provinces,omitempty"`
	Cities     []string            `json:"cities,omitempty"`
}

// LinkRuleTarget is one weighted destination of an A/B rule.
type LinkRuleTarget struct {
	URL    string `json:"url"`
	Weight int    `json:"weight"`
}

// LinkRuleSpec is the storage-neutral representation shared by the admin API,
// the redirect evaluator and the dual-stack contract tests.
type LinkRuleSpec struct {
	ID         uint64             `json:"id"`
	Priority   int                `json:"priority"`
	Enabled    bool               `json:"enabled"`
	Name       string             `json:"name,omitempty"`
	Conditions LinkRuleConditions `json:"conditions"`
	Action     string             `json:"action"`
	TargetURL  string             `json:"target_url"`
	Targets    []LinkRuleTarget   `json:"targets,omitempty"`
}

// RedirectContext is the visitor context rules are evaluated against.
type RedirectContext struct {
	UID            string
	UserAgent      string
	AcceptLanguage string
	IP             string
	Country        string // ISO 3166-1 alpha-2, "" when GeoIP is unavailable
	Province       string // GeoIP province name (e.g. 广东省), "" when unavailable
	City           string // GeoIP city name (e.g. 深圳市), "" when unavailable
	Referer        string // raw HTTP Referer header
	Query          map[string][]string
	// Now is the evaluation timestamp used by schedule conditions
	// (weekdays / time_ranges / date_range). Zero means time.Now().
	Now time.Time
}

// DetectDevice classifies a User-Agent into "desktop", "mobile" or "tablet".
// Token lists are duplicated verbatim in includes/link_rules.php so both
// redirect stacks agree.
func DetectDevice(ua string) string {
	lower := strings.ToLower(strings.TrimSpace(ua))
	if lower == "" {
		return "desktop"
	}
	for _, tok := range []string{"ipad", "tablet", "playbook", "kindle", "silk/", "nexus 7", "nexus 9", "nexus 10"} {
		if strings.Contains(lower, tok) {
			return "tablet"
		}
	}
	// Android without the "Mobile" marker is an Android tablet (phones include
	// "Mobile" in their UA; iPad was already caught above).
	if strings.Contains(lower, "android") && !strings.Contains(lower, "mobile") {
		return "tablet"
	}
	for _, tok := range []string{"mobi", "iphone", "ipod", "android", "windows phone", "blackberry", "opera mini", "iemobile", "webos"} {
		if strings.Contains(lower, tok) {
			return "mobile"
		}
	}
	return "desktop"
}

// MatchLanguage reports whether the Accept-Language header expresses a
// preference for any of the listed language prefixes. Entries with q=0 are
// explicitly rejected ("not acceptable") and never match. A listed prefix
// "zh" matches "zh", "zh-CN", "zh-Hans", ... (prefix + "-").
func MatchLanguage(header string, languages []string) bool {
	if len(languages) == 0 {
		return true
	}
	if strings.TrimSpace(header) == "" {
		return false
	}
	accepted := make([]string, 0, 4)
	for _, part := range strings.Split(header, ",") {
		fields := strings.Split(part, ";")
		tag := strings.ToLower(strings.TrimSpace(fields[0]))
		if tag == "" {
			continue
		}
		skip := false
		for _, f := range fields[1:] {
			f = strings.ToLower(strings.TrimSpace(f))
			if strings.HasPrefix(f, "q=") {
				v, err := strconv.ParseFloat(strings.TrimSpace(f[2:]), 64)
				if err != nil || v <= 0 {
					skip = true
					break
				}
			}
		}
		if skip {
			continue
		}
		accepted = append(accepted, strings.ReplaceAll(tag, "_", "-"))
	}
	for _, want := range languages {
		w := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(want), "_", "-"))
		if w == "" {
			continue
		}
		for _, tag := range accepted {
			if tag == w || strings.HasPrefix(tag, w+"-") {
				return true
			}
		}
	}
	return false
}

// MatchIP reports whether ip falls inside any exact IP or CIDR entry. Both
// IPv4 and IPv6 are supported; IPv4-mapped IPv6 addresses match IPv4 entries.
func MatchIP(ip string, entries []string) bool {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return false
	}
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			if _, cidr, err := net.ParseCIDR(entry); err == nil && cidr.Contains(parsed) {
				return true
			}
			continue
		}
		if ruleIP := net.ParseIP(entry); ruleIP != nil && ruleIP.Equal(parsed) {
			return true
		}
	}
	return false
}

// MatchQuery evaluates every query predicate (AND). Supported ops:
//
//	eq       any value of the parameter equals the expected value
//	ne       parameter present and no value equals the expected value
//	contains parameter present and any value contains the substring
//	present  parameter present (even with an empty value)
//	absent   parameter not present
func MatchQuery(query map[string][]string, conds []LinkRuleQuery) bool {
	for _, c := range conds {
		vals, present := query[c.Key]
		if !present {
			if c.Op == "absent" {
				continue
			}
			return false
		}
		switch c.Op {
		case "present":
			// present already established
		case "absent":
			return false
		case "eq":
			ok := false
			for _, v := range vals {
				if v == c.Value {
					ok = true
					break
				}
			}
			if !ok {
				return false
			}
		case "ne":
			for _, v := range vals {
				if v == c.Value {
					return false
				}
			}
		case "contains":
			ok := false
			for _, v := range vals {
				if strings.Contains(v, c.Value) {
					ok = true
					break
				}
			}
			if !ok {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// RuleConditionsMatch checks one rule's conditions against the visitor
// context. device/country are the pre-computed normalized values.
func RuleConditionsMatch(c LinkRuleConditions, ctx RedirectContext, device, country string) bool {
	if len(c.Devices) > 0 {
		ok := false
		for _, d := range c.Devices {
			if strings.EqualFold(strings.TrimSpace(d), device) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if len(c.Languages) > 0 && !MatchLanguage(ctx.AcceptLanguage, c.Languages) {
		return false
	}
	if len(c.Countries) > 0 {
		if country == "" {
			return false
		}
		ok := false
		for _, cc := range c.Countries {
			if strings.EqualFold(strings.TrimSpace(cc), country) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if len(c.IPs) > 0 && !MatchIP(ctx.IP, c.IPs) {
		return false
	}
	if len(c.Query) > 0 && !MatchQuery(ctx.Query, c.Query) {
		return false
	}
	if len(c.OS) > 0 {
		osName := DetectOS(ctx.UserAgent)
		ok := false
		for _, v := range c.OS {
			if strings.EqualFold(strings.TrimSpace(v), osName) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if len(c.Browsers) > 0 {
		browser := DetectBrowser(ctx.UserAgent)
		ok := false
		for _, v := range c.Browsers {
			if strings.EqualFold(strings.TrimSpace(v), browser) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if len(c.Referers) > 0 && !MatchReferer(ctx.Referer, c.Referers) {
		return false
	}
	if len(c.Provinces) > 0 && !matchRegionName(ctx.Province, c.Provinces) {
		return false
	}
	if len(c.Cities) > 0 && !matchRegionName(ctx.City, c.Cities) {
		return false
	}
	if len(c.Weekdays) > 0 || len(c.TimeRanges) > 0 || c.DateRange != nil {
		now := ctx.Now
		if now.IsZero() {
			now = time.Now()
		}
		local := now.In(time.Local)
		if !matchSchedule(c, local) {
			return false
		}
	}
	return true
}

// PickABTarget deterministically assigns a visitor to one weighted target.
// The bucket is CRC32(uid + "|" + client IP) mod total weight: sticky for the
// same visitor on the same link, stateless across instances, and identical in
// PHP (crc32() of the same bytes).
func PickABTarget(targets []LinkRuleTarget, uid, ip string) (string, bool) {
	total := 0
	for _, t := range targets {
		if strings.TrimSpace(t.URL) == "" || t.Weight <= 0 {
			continue
		}
		total += t.Weight
	}
	if total <= 0 {
		return "", false
	}
	bucket := int(crc32.ChecksumIEEE([]byte(uid+"|"+ip)) % uint32(total))
	acc := 0
	for _, t := range targets {
		if strings.TrimSpace(t.URL) == "" || t.Weight <= 0 {
			continue
		}
		acc += t.Weight
		if bucket < acc {
			return strings.TrimSpace(t.URL), true
		}
	}
	return "", false
}

func resolveLinkRuleTarget(r LinkRuleSpec, ctx RedirectContext) (string, bool) {
	switch r.Action {
	case LinkRuleActionRedirect:
		u := strings.TrimSpace(r.TargetURL)
		if u == "" {
			return "", false
		}
		return u, true
	case LinkRuleActionAB:
		return PickABTarget(r.Targets, ctx.UID, ctx.IP)
	default:
		return "", false
	}
}

// EvaluateLinkRules returns the destination URL of the first matching enabled
// rule (ascending priority, then id). ok is false when nothing matched and the
// caller must fall back to the link's default long URL. The input slice is not
// mutated.
func EvaluateLinkRules(rules []LinkRuleSpec, ctx RedirectContext) (target string, ruleID uint64, ok bool) {
	ordered := make([]LinkRuleSpec, len(rules))
	copy(ordered, rules)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Priority != ordered[j].Priority {
			return ordered[i].Priority < ordered[j].Priority
		}
		return ordered[i].ID < ordered[j].ID
	})
	device := DetectDevice(ctx.UserAgent)
	country := strings.ToUpper(strings.TrimSpace(ctx.Country))
	for _, r := range ordered {
		if !r.Enabled {
			continue
		}
		if !RuleConditionsMatch(r.Conditions, ctx, device, country) {
			continue
		}
		if t, matched := resolveLinkRuleTarget(r, ctx); matched {
			return t, r.ID, true
		}
	}
	return "", 0, false
}

var (
	linkRuleLangRe     = regexp.MustCompile(`^[a-z]{2,3}(-[a-z0-9]{2,8})?$`)
	linkRuleCountryRe  = regexp.MustCompile(`^[A-Z]{2}$`)
	linkRuleQueryKeyRe = regexp.MustCompile(`^[^\s&]{1,64}$`)
)

// NormalizeLinkRuleSpec validates the structural shape of one rule and returns
// a cleaned copy (trimmed strings, lower-cased devices/languages, upper-cased
// countries, canonical IP/CIDR entries). URL scheme/host/SSRF safety is left to
// the caller (the admin handler runs service.ValidateURL on every target so
// DNS-level checks stay consistent with link creation).
func NormalizeLinkRuleSpec(in LinkRuleSpec) (LinkRuleSpec, error) {
	out := in
	out.Name = strings.TrimSpace(in.Name)
	if utf8.RuneCountInString(out.Name) > 100 {
		return out, errors.New("规则名称不能超过 100 个字符")
	}
	if out.Priority < 0 || out.Priority > linkRuleMaxPriority {
		return out, fmt.Errorf("优先级必须在 0-%d 之间", linkRuleMaxPriority)
	}

	// devices
	devices := make([]string, 0, len(in.Conditions.Devices))
	seenDevices := map[string]bool{}
	for _, d := range in.Conditions.Devices {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" {
			continue
		}
		if d != "mobile" && d != "tablet" && d != "desktop" {
			return out, fmt.Errorf("不支持的设备类型：%s（可选 mobile / tablet / desktop）", d)
		}
		if !seenDevices[d] {
			seenDevices[d] = true
			devices = append(devices, d)
		}
	}

	// languages
	languages := make([]string, 0, len(in.Conditions.Languages))
	seenLangs := map[string]bool{}
	for _, l := range in.Conditions.Languages {
		l = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(l), "_", "-"))
		if l == "" {
			continue
		}
		if !linkRuleLangRe.MatchString(l) {
			return out, fmt.Errorf("语言代码格式不正确：%s（示例：zh、en、zh-cn）", l)
		}
		if !seenLangs[l] {
			seenLangs[l] = true
			languages = append(languages, l)
		}
	}
	if len(languages) > linkRuleMaxLangs {
		return out, fmt.Errorf("语言条件最多 %d 个", linkRuleMaxLangs)
	}

	// countries
	countries := make([]string, 0, len(in.Conditions.Countries))
	seenCountries := map[string]bool{}
	for _, cc := range in.Conditions.Countries {
		cc = strings.ToUpper(strings.TrimSpace(cc))
		if cc == "" {
			continue
		}
		if !linkRuleCountryRe.MatchString(cc) {
			return out, fmt.Errorf("国家/地区代码需为两位 ISO 代码（如 CN、US）：%s", cc)
		}
		if !seenCountries[cc] {
			seenCountries[cc] = true
			countries = append(countries, cc)
		}
	}
	if len(countries) > linkRuleMaxCountry {
		return out, fmt.Errorf("国家/地区条件最多 %d 个", linkRuleMaxCountry)
	}

	// IPs / CIDRs (stored canonically: single IPs as parsed IP string, CIDRs as
	// the canonical network string)
	ips := make([]string, 0, len(in.Conditions.IPs))
	seenIPs := map[string]bool{}
	for _, raw := range in.Conditions.IPs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		canonical := ""
		if strings.Contains(raw, "/") {
			_, network, err := net.ParseCIDR(raw)
			if err != nil {
				return out, fmt.Errorf("IP 网段格式不正确：%s", raw)
			}
			canonical = network.String()
		} else {
			ip := net.ParseIP(raw)
			if ip == nil {
				return out, fmt.Errorf("IP 地址格式不正确：%s", raw)
			}
			canonical = ip.String()
		}
		if !seenIPs[canonical] {
			seenIPs[canonical] = true
			ips = append(ips, canonical)
		}
	}
	if len(ips) > linkRuleMaxIPs {
		return out, fmt.Errorf("IP 条件最多 %d 个", linkRuleMaxIPs)
	}

	// query predicates
	if len(in.Conditions.Query) > linkRuleMaxQuery {
		return out, fmt.Errorf("查询参数条件最多 %d 个", linkRuleMaxQuery)
	}
	queries := make([]LinkRuleQuery, 0, len(in.Conditions.Query))
	for _, q := range in.Conditions.Query {
		q.Key = strings.TrimSpace(q.Key)
		q.Op = strings.ToLower(strings.TrimSpace(q.Op))
		if !linkRuleQueryKeyRe.MatchString(q.Key) {
			return out, errors.New("查询参数名不能为空且不能包含空格或 &，最长 64 个字符")
		}
		switch q.Op {
		case "eq", "ne", "contains", "present", "absent":
		default:
			return out, fmt.Errorf("不支持的查询参数操作符：%s（可选 eq / ne / contains / present / absent）", q.Op)
		}
		if len(q.Value) > 512 {
			return out, errors.New("查询参数匹配值不能超过 512 个字符")
		}
		if (q.Op == "present" || q.Op == "absent") && q.Value != "" {
			return out, fmt.Errorf("操作符 %s 不需要匹配值", q.Op)
		}
		queries = append(queries, q)
	}

	// v1.31: OS / browser predicates
	osList, err := normalizeRuleEnum(in.Conditions.OS, ruleOSValues, 10, "操作系统")
	if err != nil {
		return out, err
	}
	browserList, err := normalizeRuleEnum(in.Conditions.Browsers, ruleBrowserValues, 12, "浏览器")
	if err != nil {
		return out, err
	}

	// weekdays (0=Sunday .. 6=Saturday)
	weekdays := make([]int, 0, len(in.Conditions.Weekdays))
	seenWeekdays := map[int]bool{}
	for _, wd := range in.Conditions.Weekdays {
		if wd < 0 || wd > 6 {
			return out, fmt.Errorf("星期需为 0-6（0=周日）：%d", wd)
		}
		if !seenWeekdays[wd] {
			seenWeekdays[wd] = true
			weekdays = append(weekdays, wd)
		}
	}
	sort.Ints(weekdays)

	// time_ranges (HH:MM local time, start > end wraps across midnight)
	if len(in.Conditions.TimeRanges) > linkRuleMaxTimeRanges {
		return out, fmt.Errorf("时间段条件最多 %d 个", linkRuleMaxTimeRanges)
	}
	timeRanges := make([]LinkRuleTimeRange, 0, len(in.Conditions.TimeRanges))
	seenRanges := map[string]bool{}
	for _, tr := range in.Conditions.TimeRanges {
		start := strings.TrimSpace(tr.Start)
		end := strings.TrimSpace(tr.End)
		if !validClockHHMM(start) || !validClockHHMM(end) {
			return out, fmt.Errorf("时间段格式不正确：%s-%s（示例：09:00-18:00）", start, end)
		}
		if start == end {
			return out, errors.New("时间段的开始与结束时间不能相同")
		}
		key := start + "-" + end
		if !seenRanges[key] {
			seenRanges[key] = true
			timeRanges = append(timeRanges, LinkRuleTimeRange{Start: start, End: end})
		}
	}

	// date_range (inclusive YYYY-MM-DD, server local time)
	var dateRange *LinkRuleDateRange
	if in.Conditions.DateRange != nil {
		start := strings.TrimSpace(in.Conditions.DateRange.Start)
		end := strings.TrimSpace(in.Conditions.DateRange.End)
		if start != "" && !validDateYYYYMMDD(start) {
			return out, fmt.Errorf("开始日期格式不正确：%s（示例：2026-01-01）", start)
		}
		if end != "" && !validDateYYYYMMDD(end) {
			return out, fmt.Errorf("结束日期格式不正确：%s（示例：2026-12-31）", end)
		}
		if start != "" && end != "" && start > end {
			return out, errors.New("开始日期不能晚于结束日期")
		}
		if start != "" || end != "" {
			dateRange = &LinkRuleDateRange{Start: start, End: end}
		}
	}

	// referer hosts (host suffix match, "*.example.com" accepted and normalised)
	if len(in.Conditions.Referers) > linkRuleMaxReferers {
		return out, fmt.Errorf("来源域名条件最多 %d 个", linkRuleMaxReferers)
	}
	referers := make([]string, 0, len(in.Conditions.Referers))
	seenReferers := map[string]bool{}
	for _, raw := range in.Conditions.Referers {
		host, rerr := normalizeRefererPattern(raw)
		if rerr != nil {
			return out, rerr
		}
		if host == "" {
			continue
		}
		if !seenReferers[host] {
			seenReferers[host] = true
			referers = append(referers, host)
		}
	}

	// provinces / cities (Chinese names, matched after trimming 省/市 suffixes)
	provinces, err := normalizeRegionList(in.Conditions.Provinces, linkRuleMaxRegions, "省份")
	if err != nil {
		return out, err
	}
	cities, err := normalizeRegionList(in.Conditions.Cities, linkRuleMaxRegions, "城市")
	if err != nil {
		return out, err
	}

	out.Conditions = LinkRuleConditions{
		Devices:    devices,
		Languages:  languages,
		Countries:  countries,
		IPs:        ips,
		Query:      queries,
		OS:         osList,
		Browsers:   browserList,
		Weekdays:   weekdays,
		TimeRanges: timeRanges,
		DateRange:  dateRange,
		Referers:   referers,
		Provinces:  provinces,
		Cities:     cities,
	}

	out.Action = strings.ToLower(strings.TrimSpace(in.Action))
	switch out.Action {
	case LinkRuleActionRedirect:
		out.TargetURL = strings.TrimSpace(in.TargetURL)
		if out.TargetURL == "" {
			return out, errors.New("跳转规则必须填写目标地址")
		}
		if len(out.TargetURL) > linkRuleMaxURL {
			return out, fmt.Errorf("目标地址不能超过 %d 个字符", linkRuleMaxURL)
		}
		out.Targets = nil
	case LinkRuleActionAB:
		if len(in.Targets) == 0 {
			return out, errors.New("A/B 分流规则至少需要一个目标地址")
		}
		if len(in.Targets) > LinkRuleMaxTargets {
			return out, fmt.Errorf("A/B 分流最多 %d 个目标地址", LinkRuleMaxTargets)
		}
		targets := make([]LinkRuleTarget, 0, len(in.Targets))
		for _, t := range in.Targets {
			u := strings.TrimSpace(t.URL)
			if u == "" {
				return out, errors.New("A/B 分流的目标地址不能为空")
			}
			if len(u) > linkRuleMaxURL {
				return out, fmt.Errorf("目标地址不能超过 %d 个字符", linkRuleMaxURL)
			}
			if t.Weight <= 0 || t.Weight > 1000 {
				return out, errors.New("A/B 分流权重需为 1-1000 的整数")
			}
			targets = append(targets, LinkRuleTarget{URL: u, Weight: t.Weight})
		}
		out.Targets = targets
		out.TargetURL = ""
	default:
		return out, fmt.Errorf("不支持的规则动作：%s（可选 redirect / ab）", in.Action)
	}
	return out, nil
}

// ValidateLinkRules normalizes and validates a full rule set for one link.
func ValidateLinkRules(specs []LinkRuleSpec) ([]LinkRuleSpec, error) {
	if len(specs) > LinkRuleMaxRulesPerLink {
		return nil, fmt.Errorf("单条短链最多配置 %d 条规则", LinkRuleMaxRulesPerLink)
	}
	out := make([]LinkRuleSpec, 0, len(specs))
	for i, sp := range specs {
		clean, err := NormalizeLinkRuleSpec(sp)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条规则：%s", i+1, err.Error())
		}
		out = append(out, clean)
	}
	return out, nil
}

// LinkRuleURLs flattens every destination URL referenced by the rule set so
// the caller can run SSRF-safe validation (service.ValidateURL) before saving.
func LinkRuleURLs(specs []LinkRuleSpec) []string {
	urls := make([]string, 0, len(specs))
	for _, sp := range specs {
		if sp.Action == LinkRuleActionRedirect && strings.TrimSpace(sp.TargetURL) != "" {
			urls = append(urls, strings.TrimSpace(sp.TargetURL))
			continue
		}
		for _, t := range sp.Targets {
			if u := strings.TrimSpace(t.URL); u != "" {
				urls = append(urls, u)
			}
		}
	}
	return urls
}
