package handler

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"dwz-admin/internal/model"
	"dwz-admin/internal/service"
)

const (
	maxLinkPixels             = 10
	interstitialDefaultDelay  = 3
	interstitialMaxDelay      = 30
	interstitialMaxTitleRunes = 120
	interstitialMaxMsgRunes   = 255
)

var pixelIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// normalizeLinkPixels validates and canonicalises the pixel beacon list of a
// link. Only image beacons are accepted (meta / google / baidu / custom) — the
// interstitial page is served with script-src 'none', so no third-party script
// can be injected into the redirect flow.
func normalizeLinkPixels(in []model.LinkPixel) (model.LinkPixelList, error) {
	if len(in) == 0 {
		return nil, nil
	}
	if len(in) > maxLinkPixels {
		return nil, fmt.Errorf("像素追踪最多配置 %d 个", maxLinkPixels)
	}
	out := make(model.LinkPixelList, 0, len(in))
	for i, p := range in {
		typ := strings.ToLower(strings.TrimSpace(p.Type))
		switch typ {
		case "meta", "google", "baidu":
			id := strings.TrimSpace(p.ID)
			if !pixelIDRe.MatchString(id) {
				return nil, fmt.Errorf("第 %d 个像素的 ID 格式不正确（仅字母、数字、下划线和短横线，1-64 位）", i+1)
			}
			out = append(out, model.LinkPixel{Type: typ, ID: id})
		case "custom":
			raw := strings.TrimSpace(p.URL)
			if len(raw) > 1024 {
				return nil, fmt.Errorf("第 %d 个像素的图片地址不能超过 1024 个字符", i+1)
			}
			u, err := url.Parse(raw)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
				return nil, fmt.Errorf("第 %d 个像素的图片地址必须是 http/https URL", i+1)
			}
			out = append(out, model.LinkPixel{Type: typ, URL: raw})
		default:
			return nil, fmt.Errorf("不支持的像素类型：%s（可选 meta / google / baidu / custom）", p.Type)
		}
	}
	return out, nil
}

// normalizeInterstitial validates the interstitial page copy and countdown.
// An empty delay (or zero in a create request) falls back to the default 3s.
func normalizeInterstitial(title, message string, delay int) (string, string, int, error) {
	title = strings.TrimSpace(title)
	message = strings.TrimSpace(message)
	if utf8.RuneCountInString(title) > interstitialMaxTitleRunes {
		return "", "", 0, fmt.Errorf("中间页标题不能超过 %d 个字符", interstitialMaxTitleRunes)
	}
	if utf8.RuneCountInString(message) > interstitialMaxMsgRunes {
		return "", "", 0, fmt.Errorf("中间页提示语不能超过 %d 个字符", interstitialMaxMsgRunes)
	}
	if delay == 0 {
		delay = interstitialDefaultDelay
	}
	if delay < 1 || delay > interstitialMaxDelay {
		return "", "", 0, fmt.Errorf("中间页倒计时需为 1-%d 秒", interstitialMaxDelay)
	}
	return title, message, delay, nil
}

// applyCreateInterstitial validates the v1.31 interstitial / pixel options and
// copies them onto the create options (admin console only).
func applyCreateInterstitial(req CreateShortUrlRequest, opt *service.LinkOptions) error {
	title, message, delay, err := normalizeInterstitial(req.InterstitialTitle, req.InterstitialMessage, req.InterstitialDelay)
	if err != nil {
		return err
	}
	pixels, err := normalizeLinkPixels(req.Pixels)
	if err != nil {
		return err
	}
	opt.InterstitialEnabled = req.InterstitialEnabled
	opt.InterstitialTitle = title
	opt.InterstitialMessage = message
	opt.InterstitialDelay = delay
	opt.Pixels = pixels
	return nil
}

// applyUpdateInterstitial merges the optional (pointer / nil) v1.31 fields into
// the update options using the shared three-state semantics.
func applyUpdateInterstitial(opts []service.LinkUpdateOptions, req UpdateShortUrlRequest) ([]service.LinkUpdateOptions, error) {
	if req.InterstitialEnabled == nil &&
		req.InterstitialTitle == nil &&
		req.InterstitialMessage == nil &&
		req.InterstitialDelay == nil &&
		req.Pixels == nil {
		return opts, nil
	}
	var o service.LinkUpdateOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if req.InterstitialEnabled != nil {
		o.InterstitialEnabledSet = true
		o.InterstitialEnabled = *req.InterstitialEnabled
	}
	if req.InterstitialTitle != nil {
		title := strings.TrimSpace(*req.InterstitialTitle)
		if utf8.RuneCountInString(title) > interstitialMaxTitleRunes {
			return nil, fmt.Errorf("中间页标题不能超过 %d 个字符", interstitialMaxTitleRunes)
		}
		o.InterstitialTitleSet = true
		o.InterstitialTitle = title
	}
	if req.InterstitialMessage != nil {
		message := strings.TrimSpace(*req.InterstitialMessage)
		if utf8.RuneCountInString(message) > interstitialMaxMsgRunes {
			return nil, fmt.Errorf("中间页提示语不能超过 %d 个字符", interstitialMaxMsgRunes)
		}
		o.InterstitialMessageSet = true
		o.InterstitialMessage = message
	}
	if req.InterstitialDelay != nil {
		_, _, delay, err := normalizeInterstitial("", "", *req.InterstitialDelay)
		if err != nil {
			return nil, err
		}
		o.InterstitialDelaySet = true
		o.InterstitialDelay = delay
	}
	if req.Pixels != nil {
		pixels, err := normalizeLinkPixels(*req.Pixels)
		if err != nil {
			return nil, err
		}
		o.PixelsSet = true
		o.Pixels = pixels
	}
	return []service.LinkUpdateOptions{o}, nil
}

// linkPixelBeacons builds the image-beacon URLs fired by the interstitial page.
func linkPixelBeacons(pixels model.LinkPixelList, target, shortURL, cid string) []string {
	if len(pixels) == 0 {
		return nil
	}
	urls := make([]string, 0, len(pixels))
	for _, p := range pixels {
		switch p.Type {
		case "meta":
			urls = append(urls, "https://www.facebook.com/tr?id="+url.QueryEscape(p.ID)+"&ev=PageView&noscript=1")
		case "google":
			urls = append(urls, "https://www.google-analytics.com/g/collect?v=2&tid="+url.QueryEscape(p.ID)+
				"&t=pageview&dl="+url.QueryEscape(target)+"&cid="+url.QueryEscape(cid))
		case "baidu":
			urls = append(urls, "https://hm.baidu.com/hm.gif?si="+url.QueryEscape(p.ID)+"&et=0&ep="+url.QueryEscape(shortURL))
		case "custom":
			if strings.TrimSpace(p.URL) != "" {
				urls = append(urls, p.URL)
			}
		}
	}
	return urls
}
