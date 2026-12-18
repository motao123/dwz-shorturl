package handler

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
)

// brandPageCSS is the CSS shared by the branded pages (short-link error page and
// password page). It is a byte-for-byte copy of assets/brand.css, kept in sync
// by `php migrations/build_assets.php` and asserted by
// brand_pages_contract_test.go (BrandPageCSSMatchesAssets).
//
// Why a copy: assets/ lives outside the backend Go module, and go:embed cannot
// reach above the package directory. The copy is generated, never hand-edited.
//
// The same CSS is what PHP inlines (includes/function.php brand_page_css()), and
// nginx's CSP lists its sha256 as the only allowed inline style hash, so all
// three consumers stay in lockstep.
//
//go:embed brand_page.css
var brandPageCSS string

// brandPageCSSHash returns the CSP hash source ("sha256-<base64>") of
// brandPageCSS. deploy/docker/web/nginx.conf must carry this exact value in
// style-src; a test asserts it.
func brandPageCSSHash() string {
	sum := sha256.Sum256([]byte(brandPageCSS))
	return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}
