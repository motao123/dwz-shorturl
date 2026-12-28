package handler

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"dwz-admin/internal/model"
)

// Bio 2.0 (v1.32) metadata: accent palette, button shapes, social platforms
// with inline SVG icons, contact fields and vCard generation. Everything on the
// public page is server-rendered without JavaScript, so icons are inline SVG and
// the accent palette is a fixed whitelist compiled to CSS classes (the strict
// CSP forbids inline style attributes).

const (
	bioMaxSocials       = 10
	bioSocialURLMax     = 2048
	bioLeadNameMax      = 100
	bioLeadEmailMax     = 120
	bioLeadPhoneMax     = 40
	bioLeadMessageMax   = 1000
	bioLeadExportMax    = 5000
	bioContactTextMax   = 100
	bioLeadFormTitleMax = 100
	bioLeadFormNoteMax  = 255
)

// bioAccentPresets is the only set of accent colours a page may use. Each entry
// maps to a `.bio--accent-<class>` rule in assets/bio.css so the colour never
// needs an inline style (blocked by style-src 'self').
var bioAccentPresets = []struct {
	Hex   string
	Class string
	Label string
}{
	{"#155eef", "blue", "品牌蓝"},
	{"#6d28d9", "violet", "紫罗兰"},
	{"#db2777", "rose", "玫红"},
	{"#d97706", "amber", "琥珀"},
	{"#059669", "emerald", "翠绿"},
	{"#0d9488", "teal", "青碧"},
	{"#0f172a", "slate", "墨黑"},
	{"#dc2626", "crimson", "朱红"},
}

func normalizeBioAccent(raw string) (string, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return "", nil
	}
	for _, p := range bioAccentPresets {
		if p.Hex == raw {
			return raw, nil
		}
	}
	return "", fmt.Errorf("主题配色仅支持预设色板（%s 等）", "品牌蓝 / 紫罗兰 / 玫红 / 琥珀 / 翠绿 / 青碧 / 墨黑 / 朱红")
}

func bioAccentClass(hex string) string {
	hex = strings.ToLower(strings.TrimSpace(hex))
	for _, p := range bioAccentPresets {
		if p.Hex == hex {
			return p.Class
		}
	}
	return ""
}

func normalizeBioButtonStyle(raw string) (string, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	switch raw {
	case "", "rounded":
		return "rounded", nil
	case "pill", "square":
		return raw, nil
	}
	return "", fmt.Errorf("按钮样式仅支持 rounded / pill / square")
}

var (
	bioEmailRe = regexp.MustCompile(`^[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}$`)
	bioPhoneRe = regexp.MustCompile(`^[0-9+\-() ]{5,40}$`)
)

func normalizeBioContactText(label, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if utf8.RuneCountInString(raw) > bioContactTextMax {
		return "", fmt.Errorf("%s不能超过 %d 个字符", label, bioContactTextMax)
	}
	return raw, nil
}

func normalizeBioContactEmail(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > bioLeadEmailMax || !bioEmailRe.MatchString(raw) {
		return "", fmt.Errorf("联系邮箱格式不正确")
	}
	return raw, nil
}

func normalizeBioContactPhone(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if !bioPhoneRe.MatchString(raw) {
		return "", fmt.Errorf("联系电话仅支持数字、空格与 + - ( )，5–40 个字符")
	}
	return raw, nil
}

// bioSocialPlatform describes one supported social icon. Kind decides how the
// value is validated and rendered:
//
//	link  — http/https URL rendered as an outbound link
//	email — e-mail address normalised to mailto:
//	text  — non-clickable handle (WeChat id) rendered as a labelled badge
type bioSocialPlatform struct {
	Key   string
	Label string
	Kind  string
	Icon  string
}

var bioSocialPlatforms = []bioSocialPlatform{
	{Key: "website", Label: "网站", Kind: "link", Icon: `<circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3a14.5 14.5 0 0 1 0 18a14.5 14.5 0 0 1 0-18z"/>`},
	{Key: "github", Label: "GitHub", Kind: "link", Icon: `<path d="M8.5 9l-3 3 3 3"/><path d="M15.5 9l3 3-3 3"/><path d="M13.5 6l-3 12"/>`},
	{Key: "x", Label: "X", Kind: "link", Icon: `<path d="M5 5l14 14"/><path d="M19 5L5 19"/>`},
	{Key: "weibo", Label: "微博", Kind: "link", Icon: `<circle cx="10" cy="14.5" r="4.5"/><path d="M10 12.5a2 2 0 0 1 2 2"/><path d="M15.5 9.5a4 4 0 0 1 4 4"/><path d="M15.5 5.5a8 8 0 0 1 5 8"/>`},
	{Key: "bilibili", Label: "哔哩哔哩", Kind: "link", Icon: `<rect x="3" y="7" width="18" height="13" rx="3"/><path d="M8 3.5l3 3.5"/><path d="M16 3.5l-3 3.5"/><path d="M9 12v3"/><path d="M15 12v3"/>`},
	{Key: "zhihu", Label: "知乎", Kind: "link", Icon: `<circle cx="12" cy="12" r="9"/><path d="M9.3 9.2a2.7 2.7 0 1 1 4.2 2.2c-.9.6-1.5 1.1-1.5 2.1"/><circle cx="12" cy="16.6" r="0.7" fill="currentColor" stroke="none"/>`},
	{Key: "douyin", Label: "抖音", Kind: "link", Icon: `<path d="M9 17.5V6l10-2v10.5"/><circle cx="6.5" cy="17.5" r="2.5"/><circle cx="16.5" cy="14.5" r="2.5"/>`},
	{Key: "xiaohongshu", Label: "小红书", Kind: "link", Icon: `<path d="M4.5 5.5a2 2 0 0 1 2-2H19.5v17H6.5a2 2 0 0 1-2-2z"/><path d="M8.5 8h7"/><path d="M8.5 12h7"/>`},
	{Key: "wechat", Label: "微信", Kind: "text", Icon: `<path d="M21 11.5a8 8 0 0 1-11.6 7.1L4 20l1.1-4.4A8 8 0 1 1 21 11.5z"/>`},
	{Key: "email", Label: "邮箱", Kind: "email", Icon: `<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3.5 7.5l8.5 5.5 8.5-5.5"/>`},
	{Key: "telegram", Label: "Telegram", Kind: "link", Icon: `<path d="M21 3.5L3 10.8l6 2.2.5 6.5 3.2-4.2 5 3.7z"/><path d="M9 13l8-6"/>`},
	{Key: "youtube", Label: "YouTube", Kind: "link", Icon: `<rect x="3" y="6" width="18" height="12" rx="4"/><path d="M10.5 9.5l4.5 2.5-4.5 2.5z"/>`},
	{Key: "linkedin", Label: "LinkedIn", Kind: "link", Icon: `<rect x="3" y="7" width="18" height="13" rx="2"/><path d="M8 7V5.5a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2V7"/><path d="M3 13h18"/>`},
	{Key: "rss", Label: "RSS", Kind: "link", Icon: `<circle cx="6" cy="18" r="1.5"/><path d="M4 11a9 9 0 0 1 9 9"/><path d="M4 5a15 15 0 0 1 15 15"/>`},
}

func bioSocialPlatformByKey(key string) (bioSocialPlatform, bool) {
	for _, p := range bioSocialPlatforms {
		if p.Key == key {
			return p, true
		}
	}
	return bioSocialPlatform{}, false
}

// BioSocialInput is the API payload for one social icon.
type BioSocialInput struct {
	Platform string `json:"platform"`
	URL      string `json:"url"`
}

// normalizeBioSocials validates and canonicalises the social icon list. Each
// platform may appear once; e-mail addresses are stored with a mailto: prefix.
func normalizeBioSocials(in []BioSocialInput) (model.BioSocialList, error) {
	if len(in) == 0 {
		return nil, nil
	}
	if len(in) > bioMaxSocials {
		return nil, fmt.Errorf("社交图标最多 %d 个", bioMaxSocials)
	}
	seen := make(map[string]bool, len(in))
	out := make(model.BioSocialList, 0, len(in))
	for i, s := range in {
		key := strings.ToLower(strings.TrimSpace(s.Platform))
		def, ok := bioSocialPlatformByKey(key)
		if !ok {
			return nil, fmt.Errorf("第 %d 个社交图标平台不支持：%s", i+1, strings.TrimSpace(s.Platform))
		}
		if seen[key] {
			return nil, fmt.Errorf("社交图标平台重复：%s（每个平台只能出现一次）", def.Label)
		}
		seen[key] = true
		raw := strings.TrimSpace(s.URL)
		if raw == "" {
			return nil, fmt.Errorf("第 %d 个社交图标（%s）缺少地址或账号", i+1, def.Label)
		}
		switch def.Kind {
		case "email":
			addr := raw
			if len(addr) >= 7 && strings.EqualFold(addr[:7], "mailto:") {
				addr = addr[7:]
			}
			addr = strings.TrimSpace(addr)
			if len(addr) > bioLeadEmailMax || !bioEmailRe.MatchString(addr) {
				return nil, fmt.Errorf("第 %d 个社交图标（%s）邮箱地址格式不正确", i+1, def.Label)
			}
			raw = "mailto:" + addr
		case "text":
			if utf8.RuneCountInString(raw) > 60 {
				return nil, fmt.Errorf("第 %d 个社交图标（%s）账号不能超过 60 个字符", i+1, def.Label)
			}
		default:
			if len(raw) > bioSocialURLMax {
				return nil, fmt.Errorf("第 %d 个社交图标（%s）地址不能超过 %d 个字符", i+1, def.Label, bioSocialURLMax)
			}
			u, err := url.Parse(raw)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
				return nil, fmt.Errorf("第 %d 个社交图标（%s）地址必须是 http/https URL", i+1, def.Label)
			}
		}
		out = append(out, model.BioSocial{Platform: key, URL: raw})
	}
	return out, nil
}

// vcardEscape escapes a text value per RFC 6350 §3.4 (backslash, comma,
// semicolon, newline).
func vcardEscape(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "\n", "\\n")
	s = strings.ReplaceAll(s, ",", "\\,")
	s = strings.ReplaceAll(s, ";", "\\;")
	return s
}

// foldVCardLine folds a content line at 75 octets using CRLF + space, never
// splitting a UTF-8 rune.
func foldVCardLine(line string) string {
	const limit = 73 // leave room for the leading space on continuation lines
	if len(line) <= limit {
		return line
	}
	var b strings.Builder
	cur := 0
	for _, r := range line {
		n := utf8.RuneLen(r)
		if cur+n > limit && cur > 0 {
			b.WriteString("\r\n ")
			cur = 0
		}
		b.WriteRune(r)
		cur += n
	}
	return b.String()
}

// buildBioVCard renders a vCard 3.0 file for a link-in-bio page.
func buildBioVCard(page *model.BioPage, links []model.BioLink, canonical string) string {
	lines := []string{"BEGIN:VCARD", "VERSION:3.0"}
	name := vcardEscape(page.Title)
	if name != "" {
		lines = append(lines, "N:;"+name+";;;")
		lines = append(lines, "FN:"+name)
	}
	lines = append(lines, "NICKNAME:"+vcardEscape(page.Slug))
	if page.Company != "" {
		lines = append(lines, "ORG:"+vcardEscape(page.Company))
	}
	if page.Role != "" {
		lines = append(lines, "TITLE:"+vcardEscape(page.Role))
	}
	if page.ContactPhone != "" {
		lines = append(lines, "TEL;TYPE=CELL:"+vcardEscape(page.ContactPhone))
	}
	if page.ContactEmail != "" {
		lines = append(lines, "EMAIL;TYPE=INTERNET:"+vcardEscape(page.ContactEmail))
	}
	if page.Location != "" {
		lines = append(lines, "ADR;TYPE=WORK:;;"+vcardEscape(page.Location)+";;;;")
	}
	if canonical != "" {
		lines = append(lines, "URL:"+vcardEscape(canonical))
	}
	for _, l := range links {
		if serviceURLSafe(l.URL) {
			lines = append(lines, "URL:"+vcardEscape(l.URL))
		}
	}
	if page.Bio != "" {
		lines = append(lines, "NOTE:"+vcardEscape(page.Bio))
	}
	lines = append(lines, "END:VCARD")
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(foldVCardLine(l))
		b.WriteString("\r\n")
	}
	return b.String()
}

// serviceURLSafe mirrors the minimal http/https check used by the redirector so
// a malformed legacy link never lands in a vCard.
func serviceURLSafe(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// csvSafeCell neutralises spreadsheet formula injection (cells beginning with
// = + - @ tab or CR) by prefixing a single quote.
func csvSafeCell(v string) string {
	if v == "" {
		return v
	}
	switch v[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + v
	}
	return v
}
