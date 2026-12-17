package pkg

import (
	"testing"
	"time"
)

func TestParseLinkStartAtEmptyAndFormats(t *testing.T) {
	if got, err := ParseLinkStartAt("  "); err != nil || got != nil {
		t.Fatalf("empty input should return nil,nil; got %v %v", got, err)
	}
	cases := []struct {
		raw  string
		want string
	}{
		{"2026-12-20 08:30:00", "2026-12-20 08:30:00"},
		{"2026-12-20T08:30", "2026-12-20 08:30:00"},
		{"2026-12-20", "2026-12-20 00:00:00"},
	}
	for _, tc := range cases {
		got, err := ParseLinkStartAt(tc.raw)
		if err != nil || got == nil {
			t.Fatalf("%q: unexpected %v %v", tc.raw, got, err)
		}
		if want, _ := time.ParseInLocation("2006-01-02 15:04:05", tc.want, time.Local); !got.Equal(want) {
			t.Errorf("%q: got %v want %v", tc.raw, got, want)
		}
	}
	// RFC3339 carries an explicit offset and stays absolute.
	got, err := ParseLinkStartAt("2026-12-20T08:30:00+08:00")
	if err != nil || got == nil || got.UTC().Hour() != 0 {
		t.Fatalf("rfc3339 parse failed: %v %v", got, err)
	}
	if _, err := ParseLinkStartAt("next week"); err == nil {
		t.Fatal("invalid input should be rejected")
	}
}

func TestValidateLinkWindow(t *testing.T) {
	now := time.Now()
	later := now.Add(time.Hour)
	if err := ValidateLinkWindow(&now, nil); err != nil {
		t.Fatalf("start without expiry should pass: %v", err)
	}
	if err := ValidateLinkWindow(nil, &now); err != nil {
		t.Fatalf("expiry without start should pass: %v", err)
	}
	if err := ValidateLinkWindow(&later, &now); err == nil {
		t.Fatal("start after expiry must be rejected")
	}
	if err := ValidateLinkWindow(&now, &later); err != nil {
		t.Fatalf("start before expiry should pass: %v", err)
	}
	if err := ValidateLinkWindow(&now, &now); err == nil {
		t.Fatal("equal start/expiry must be rejected")
	}
}
