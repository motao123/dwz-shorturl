package service

import (
	"strings"
	"testing"
)

func TestTruncateDeepReason(t *testing.T) {
	short := "正文关键词命中: bet365"
	if got := truncateDeepReason(short); got != short {
		t.Fatalf("short reason changed: %q", got)
	}

	long := strings.Repeat("彩", 100)
	got := truncateDeepReason(long)
	runes := []rune(got)
	if len(runes) != 60 {
		t.Fatalf("truncated reason has %d runes, want 60", len(runes))
	}
	if !strings.HasSuffix(got, "彩") {
		t.Fatal("reason was cut in the middle of a multi-byte character")
	}
}
