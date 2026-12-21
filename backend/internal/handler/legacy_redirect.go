package handler

import (
	"net/http"
	"net/url"
	"strings"

	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

// Do is the single-stack replacement for the retired do.php redirect entry
// point: GET/POST /do.php?uid=<code>. It validates the uid the same way the
// PHP file did (1-3 code segments) and then hands the request to the shared
// redirect pipeline used by /r/:code, so password pages, unlock cookies, visit
// caps, conditional rules, query forwarding, Open Graph previews, error pages
// and click accounting are identical on both public URLs.
func (h *LegacyFrontHandler) Do(c *gin.Context) {
	uid := strings.TrimSpace(c.Query("uid"))
	if uid == "" || !pkg.CustomCodePattern.MatchString(uid) {
		renderErrorPage(c, http.StatusNotFound, errorPageNotFound)
		return
	}

	// Drop the routing parameter uid before handing over: the remaining query
	// string is what forward_query / conditional rules / tracking must see.
	kept := make([]string, 0)
	rawQuery := c.Request.URL.RawQuery
	if rawQuery != "" {
		for _, pair := range strings.Split(rawQuery, "&") {
			if pair == "" {
				continue
			}
			rawKey := pair
			if i := strings.IndexByte(pair, '='); i >= 0 {
				rawKey = pair[:i]
			}
			if decoded, err := url.QueryUnescape(rawKey); err == nil && decoded == "uid" {
				continue
			}
			kept = append(kept, pair)
		}
	}
	c.Request.URL.RawQuery = strings.Join(kept, "&")
	c.Request.URL.Path = "/r/" + uid
	if h.redirect == nil {
		renderErrorPage(c, http.StatusServiceUnavailable, errorPageUnavailable)
		return
	}
	h.redirect.redirectCode(c, uid)
}
