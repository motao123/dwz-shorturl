package model

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

// LinkPixel is one tracking beacon fired when a link's interstitial page is
// shown (v1.31). Type selects how the beacon URL is built:
//
//	meta   — Meta (Facebook) Pixel image beacon, ID = pixel id
//	google — Google Analytics 4 image beacon, ID = measurement id (G-XXXX)
//	baidu  — Baidu Tongji image beacon, ID = site id
//	custom — arbitrary image pixel URL (http/https only)
//
// Only image beacons are supported on purpose: the interstitial page runs under
// a script-free CSP (script-src 'none'), so third-party scripts can never be
// injected into the redirect flow.
type LinkPixel struct {
	Type string `json:"type"`
	ID   string `json:"id,omitempty"`
	URL  string `json:"url,omitempty"`
}

// LinkPixelList is stored as a JSON array in short_urls.pixels and serialised as
// a JSON array in API responses.
type LinkPixelList []LinkPixel

// Value implements driver.Valuer.
func (l LinkPixelList) Value() (driver.Value, error) {
	if len(l) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal(l)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan implements sql.Scanner.
func (l *LinkPixelList) Scan(v interface{}) error {
	if v == nil {
		*l = nil
		return nil
	}
	var raw []byte
	switch t := v.(type) {
	case []byte:
		raw = t
	case string:
		raw = []byte(t)
	default:
		return fmt.Errorf("LinkPixelList: unsupported scan type %T", v)
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		*l = nil
		return nil
	}
	return json.Unmarshal(raw, l)
}
