package pkg

import "strings"

// botUserAgentTokens lists lowercase substrings that identify crawlers, link
// previewers, uptime monitors, headless browsers and scripted HTTP clients.
// The admin analytics default (analytics.filter_bots=true) excludes these from
// click stats, click counters, visit caps and link.clicked webhooks, so a
// link pasted into Slack doesn't look like real traffic and a monitoring probe
// can't exhaust a one-time link.
//
// Order does not matter; matching is a simple case-insensitive substring scan
// (a UA is at most a few hundred bytes, so the linear scan is cheap and keeps
// the hot redirect path allocation-free).
var botUserAgentTokens = []string{
	// Search engine / SEO crawlers
	"bot", "spider", "crawler", "crawl", "slurp", "scrape",
	"googlebot", "bingbot", "baiduspider", "sogou", "360spider", "yisouspider",
	"bytespider", "petalbot", "yandex", "duckduckbot", "applebot", "seznambot",
	"google-inspectiontool", "mediapartners-google", "adsbot-google", "apis-google",
	"feedfetcher-google", "googleother", "mj12bot", "ahrefsbot", "semrushbot",
	"dotbot", "rogerbot", "exabot", "blexbot", "megaindex",
	// Link previews / social unfurlers
	"facebookexternalhit", "twitterbot", "telegrambot", "slackbot", "discordbot",
	"linkedinbot", "whatsapp", "skypeuripreview", "embedly", "quora link preview",
	"vkshare", "redditbot", "pinterest", "tumblr", "mastodon", "bluesky", "cardyb",
	"bingpreview", "outbrain", "nuzzel",
	// Uptime monitors / synthetic probes
	"uptimerobot", "uptime", "pingdom", "statuscake", "site24x7", "gtmetrix",
	"pagespeed", "lighthouse", "newrelic", "datadog", "better uptime", "freshping",
	"monitoring", "check_http", "nagios", "zabbix", "prometheus",
	// Headless browsers / automation frameworks
	"headlesschrome", "headless", "phantomjs", "puppeteer", "playwright",
	"selenium", "webdriver", "cypress",
	// Scripted HTTP clients (browsers never send these)
	"curl/", "wget/", "python-requests", "python-urllib", "python-httpx", "aiohttp",
	"httpx", "go-http-client", "okhttp", "java/", "libwww", "httpclient",
	"node-fetch", "axios/", "postmanruntime", "insomnia", "httpie", "scrapy",
	"ruby", "php/", "guzzle", "apache-httpclient", "restsharp", "dart/",
}

// IsBotUserAgent reports whether ua belongs to an automated client. An empty
// or whitespace-only User-Agent is treated as a bot as well: every mainstream
// browser sends one, while scripts and probes routinely omit it.
func IsBotUserAgent(ua string) bool {
	ua = strings.TrimSpace(ua)
	if ua == "" {
		return true
	}
	lower := strings.ToLower(ua)
	for _, tok := range botUserAgentTokens {
		if strings.Contains(lower, tok) {
			return true
		}
	}
	return false
}
