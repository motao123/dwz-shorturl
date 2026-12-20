package pkg

import "testing"

func TestIsBotUserAgent(t *testing.T) {
	human := []struct {
		name string
		ua   string
	}{
		{"chrome windows", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"},
		{"safari iphone", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1"},
		{"firefox linux", "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0"},
		{"edge windows", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0"},
		{"wechat", "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/116.0.0.0 Mobile Safari/537.36 MicroMessenger/8.0.50"},
		{"android samsung", "Mozilla/5.0 (Linux; Android 13; SM-S918B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/23.0 Chrome/115.0.0.0 Mobile Safari/537.36"},
	}
	for _, tc := range human {
		if IsBotUserAgent(tc.ua) {
			t.Errorf("%s UA was misclassified as a bot: %s", tc.name, tc.ua)
		}
	}

	bots := []struct {
		name string
		ua   string
	}{
		{"empty", ""},
		{"whitespace", "   "},
		{"googlebot", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"},
		{"bingbot", "Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)"},
		{"facebook preview", "facebookexternalhit/1.1 (+http://www.facebook.com/externalhit_uatext.php)"},
		{"twitterbot", "Twitterbot/1.0"},
		{"slackbot", "Slackbot-LinkExpanding 1.0 (+https://api.slack.com/robots)"},
		{"whatsapp", "WhatsApp/2.23.20.0 A"},
		{"telegram", "TelegramBot (like TwitterBot)"},
		{"headless chrome", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/131.0.0.0 Safari/537.36"},
		{"puppeteer", "Puppeteer"},
		{"playwright", "Mozilla/5.0 Playwright/1.49"},
		{"curl", "curl/8.5.0"},
		{"wget", "Wget/1.21.4"},
		{"python requests", "python-requests/2.32.3"},
		{"go http client", "Go-http-client/1.1"},
		{"uptime robot", "Mozilla/5.0+(compatible; UptimeRobot/2.0; http://www.uptimerobot.com/)"},
		{"bytespider", "Mozilla/5.0 (Linux; Android 5.0) AppleWebKit/537.36 (KHTML, like Gecko) Mobile Safari/537.36 (compatible; Bytespider; spider-feedback@bytedance.com)"},
		{"lighthouse", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36 Chrome-Lighthouse"},
	}
	for _, tc := range bots {
		if !IsBotUserAgent(tc.ua) {
			t.Errorf("%s UA should be classified as a bot: %q", tc.name, tc.ua)
		}
	}
}
