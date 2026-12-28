package pkg

import "testing"

func TestClassifyRefererAI(t *testing.T) {
	cases := map[string]string{
		"":                                     RefererDirect,
		"https://chatgpt.com/c/abc":            RefererAI,
		"https://chat.openai.com/":             RefererAI,
		"https://www.perplexity.ai/search?q=x": RefererAI,
		"https://claude.ai/chat":               RefererAI,
		"https://gemini.google.com/app":        RefererAI,
		"https://www.doubao.com/chat/":         RefererAI,
		"https://kimi.moonshot.cn/":            RefererAI,
		"https://chat.deepseek.com/":           RefererAI,
		"https://yuanbao.tencent.com/":         RefererAI,
		"https://www.baidu.com/s?wd=dwz":       RefererSearch,
		"https://www.google.com/search?q=dwz":  RefererSearch,
		"https://mp.weixin.qq.com/s/xxx":       RefererSocial,
		"https://weibo.com/":                   RefererSocial,
		"https://news.example.com/article/1":   RefererOther,
	}
	for ref, want := range cases {
		if got := ClassifyReferer(ref); got != want {
			t.Errorf("ClassifyReferer(%q) = %q, want %q", ref, got, want)
		}
	}
}
