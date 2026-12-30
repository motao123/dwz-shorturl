package pkg

import (
	"strings"
	"testing"
)

func TestExtractUTMParams(t *testing.T) {
	got := ExtractUTMParams("https://example.com/landing?utm_source=wechat&utm_medium=social&utm_campaign=spring%202026&utm_term=shortlink&utm_content=bannerA&keep=1")
	want := UTMParams{Source: "wechat", Medium: "social", Campaign: "spring 2026", Term: "shortlink", Content: "bannerA"}
	if got != want {
		t.Fatalf("ExtractUTMParams = %+v, want %+v", got, want)
	}
	if !got.HasAny() {
		t.Fatal("HasAny must be true")
	}
}

func TestExtractUTMParamsEmptyAndInvalid(t *testing.T) {
	for _, raw := range []string{
		"",
		"https://example.com/landing",
		"https://example.com/landing?utm_source=&utm_medium=#frag",
		"::not-a-url",
	} {
		if got := ExtractUTMParams(raw); got.HasAny() {
			t.Errorf("ExtractUTMParams(%q) = %+v, want empty", raw, got)
		}
	}
}

func TestExtractUTMParamsTrimsAndCaps(t *testing.T) {
	long := strings.Repeat("x", UTMMaxLen+20)
	got := ExtractUTMParams("https://example.com/?utm_source=%20%20" + long + "%20%20&utm_campaign=%20summer%20")
	if got.Source != strings.Repeat("x", UTMMaxLen) {
		t.Fatalf("source length = %d, want cap %d", len(got.Source), UTMMaxLen)
	}
	if got.Campaign != "summer" {
		t.Fatalf("campaign = %q, want trimmed summer", got.Campaign)
	}
	if got.Medium != "" || got.Term != "" || got.Content != "" {
		t.Fatalf("unexpected extra params: %+v", got)
	}
}
