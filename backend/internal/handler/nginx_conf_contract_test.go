package handler

import (
	"path/filepath"
	"strings"
	"testing"
)

// nginx parses map-block keys at config-load time: a regex key containing a
// quantifier such as {2,15} that is not quoted is read as the start of a
// config block and aborts startup with `unexpected "{"` before the container
// can serve anything. v1.27.0 shipped two unquoted map regex keys for the new
// short-code referrer-policy entries and the tag E2E caught it at boot; this
// test keeps the quoting rule pinned.
func TestNginxMapRegexKeysAreQuoted(t *testing.T) {
	conf := repoFile(t, filepath.Join("deploy", "docker", "web", "nginx.conf"))
	inMap := false
	checked := 0
	for i, line := range strings.Split(conf, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "map ") && strings.HasSuffix(trim, "{") {
			inMap = true
			continue
		}
		if inMap && trim == "}" {
			inMap = false
			continue
		}
		if !inMap || trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		quoted := strings.HasPrefix(trim, `"`)
		key := trim
		if quoted {
			key = strings.TrimPrefix(key, `"`)
		}
		if strings.HasPrefix(key, "~") {
			checked++
			if !quoted && strings.Contains(trim, "{") {
				t.Errorf("deploy/docker/web/nginx.conf:%d map regex key must be quoted when it contains {...}: %s", i+1, trim)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no regex map keys found in deploy/docker/web/nginx.conf; parser needs updating")
	}
}
