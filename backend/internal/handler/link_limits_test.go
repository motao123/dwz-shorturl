package handler

import (
	"strings"
	"testing"
	"time"
)

func TestParseCreateLinkOptions(t *testing.T) {
	opts, err := parseCreateLinkOptions("", nil)
	if err != nil || opts.StartAt != nil || opts.MaxVisits != nil {
		t.Fatalf("empty options should be nil: %+v %v", opts, err)
	}
	max := int64(1)
	opts, err = parseCreateLinkOptions("2026-12-20 09:30:00", &max)
	if err != nil || opts.StartAt == nil || opts.MaxVisits == nil || *opts.MaxVisits != 1 {
		t.Fatalf("valid options rejected: %+v %v", opts, err)
	}
	for _, bad := range []int64{0, -1, 1000001} {
		v := bad
		if _, err := parseCreateLinkOptions("", &v); err == nil {
			t.Errorf("max_visits=%d should be rejected", bad)
		}
	}
	if _, err := parseCreateLinkOptions("not-a-date", nil); err == nil {
		t.Error("invalid start_at should be rejected")
	}
}

func TestParseUpdateLinkOptionsThreeState(t *testing.T) {
	if opts, err := parseUpdateLinkOptions(nil, nil); err != nil || opts != nil {
		t.Fatalf("omitted fields must mean unchanged: %v %v", opts, err)
	}
	empty := ""
	zero := int64(0)
	opts, err := parseUpdateLinkOptions(&empty, &zero)
	if err != nil || len(opts) != 1 || !opts[0].StartAtSet || opts[0].StartAt != nil || !opts[0].MaxVisitsSet || opts[0].MaxVisits != nil {
		t.Fatalf("empty/0 must clear: %+v %v", opts, err)
	}
	st := "2026-12-21T10:00:00+08:00"
	mv := int64(5)
	opts, err = parseUpdateLinkOptions(&st, &mv)
	if err != nil || opts[0].StartAt == nil || opts[0].MaxVisits == nil || *opts[0].MaxVisits != 5 {
		t.Fatalf("valid update options rejected: %+v %v", opts, err)
	}
	bad := int64(-3)
	if _, err := parseUpdateLinkOptions(nil, &bad); err == nil || !strings.Contains(err.Error(), "最大访问次数") {
		t.Fatalf("negative max_visits must be rejected, got %v", err)
	}
	if _, err := parseUpdateLinkOptions(&st, nil); err != nil {
		t.Fatalf("start_at only update should pass: %v", err)
	}
	if opts[0].StartAt == nil || opts[0].StartAt.IsZero() || opts[0].StartAt.Before(time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected parsed start_at: %v", opts[0].StartAt)
	}
}
