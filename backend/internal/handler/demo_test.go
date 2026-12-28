package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

func newDemoTestHandler(t *testing.T) (*DemoHandler, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if config.Get() == nil {
		path := filepath.Join(t.TempDir(), "config.yaml")
		body := `jwt:
  secret: test-secret-for-unit-tests-only
  member_secret: test-member-secret-for-unit-tests
public:
  base_url: http://example.test
`
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("write test config: %v", err)
		}
		if err := config.Init(path); err != nil {
			t.Fatalf("init test config: %v", err)
		}
	}
	db := newV121TestDB(t)
	if err := db.AutoMigrate(&model.Domain{}); err != nil {
		t.Fatalf("automigrate domain: %v", err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:0"})
	svc := service.NewShortUrlService(
		repository.NewShortUrlRepo(db),
		rdb,
		db,
		nil,
		repository.NewDomainRepo(db),
		nil,
	)
	h := NewDemoHandler(db, svc, nil)
	r := gin.New()
	r.POST("/admin/api/demo/seed", func(c *gin.Context) {
		c.Set("workspace_id", uint64(service.DefaultWorkspaceID))
		c.Set("user_id", uint64(1))
		h.Seed(c)
	})
	r.DELETE("/admin/api/demo/cleanup", func(c *gin.Context) {
		c.Set("workspace_id", uint64(service.DefaultWorkspaceID))
		c.Set("user_id", uint64(1))
		h.Cleanup(c)
	})
	return h, r
}

type demoResp struct {
	Code int `json:"code"`
	Data struct {
		Created  int `json:"created"`
		Existing int `json:"existing"`
		Clicks   int `json:"clicks"`
		Deleted  int `json:"deleted"`
		Links    []struct {
			UID string `json:"uid"`
		} `json:"links"`
	} `json:"data"`
}

func parseDemoResponse(t *testing.T, body []byte) demoResp {
	t.Helper()
	var out demoResp
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode response: %v (%s)", err, body)
	}
	return out
}

// TestDemoSeedCreatesClickHistory verifies the v1.30 onboarding polish: demo
// seeding now also generates click logs across the last 7 days so the dashboard
// and charts are populated immediately, and cleanup removes both links and
// their click history (leaving real links untouched).
func TestDemoSeedCreatesClickHistory(t *testing.T) {
	h, r := newDemoTestHandler(t)

	// A real (non-demo) link that cleanup must never touch.
	real := model.ShortUrl{WorkspaceID: service.DefaultWorkspaceID, UID: "keepreal", LongURL: "https://example.com/keep", URLHash: "hash-keepreal", Status: 1}
	if err := h.db.Create(&real).Error; err != nil {
		t.Fatalf("seed real link: %v", err)
	}

	seed := func() demoResp {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/admin/api/demo/seed", nil)
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("seed status=%d body=%s", w.Code, w.Body.String())
		}
		return parseDemoResponse(t, w.Body.Bytes())
	}

	first := seed()
	if first.Code != 0 || first.Data.Created != len(demoSeedSpecs) || len(first.Data.Links) != first.Data.Created {
		t.Fatalf("unexpected seed response: %+v", first)
	}
	if first.Data.Clicks <= 0 {
		t.Fatalf("demo seed must report synthetic clicks, got %d", first.Data.Clicks)
	}
	var logs int64
	if err := h.db.Model(&model.ClickLog{}).Count(&logs).Error; err != nil {
		t.Fatalf("count click logs: %v", err)
	}
	if int(logs) != first.Data.Clicks {
		t.Fatalf("click logs=%d response clicks=%d", logs, first.Data.Clicks)
	}
	var clicks int64
	if err := h.db.Model(&model.ShortUrl{}).Where("is_demo = ?", true).Select("COALESCE(SUM(clicks),0)").Scan(&clicks).Error; err != nil {
		t.Fatalf("sum demo clicks: %v", err)
	}
	if int(clicks) != first.Data.Clicks {
		t.Fatalf("short_urls.clicks sum=%d response clicks=%d", clicks, first.Data.Clicks)
	}

	// Idempotent: a second seed neither duplicates links nor adds click rows.
	second := seed()
	if second.Data.Created != 0 || second.Data.Existing != len(demoSeedSpecs) {
		t.Fatalf("second seed should be idempotent: %+v", second)
	}
	var logsAfterSecond int64
	h.db.Model(&model.ClickLog{}).Count(&logsAfterSecond)
	if logsAfterSecond != logs {
		t.Fatalf("second seed must not append clicks: before=%d after=%d", logs, logsAfterSecond)
	}

	cleanup := func() demoResp {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodDelete, "/admin/api/demo/cleanup", nil)
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("cleanup status=%d body=%s", w.Code, w.Body.String())
		}
		return parseDemoResponse(t, w.Body.Bytes())
	}
	cleaned := cleanup()
	if cleaned.Data.Deleted != len(demoSeedSpecs) {
		t.Fatalf("cleanup deleted=%d want %d", cleaned.Data.Deleted, len(demoSeedSpecs))
	}
	var remainingLogs, remainingDemo, remainingReal int64
	h.db.Model(&model.ClickLog{}).Count(&remainingLogs)
	h.db.Model(&model.ShortUrl{}).Where("is_demo = ?", true).Count(&remainingDemo)
	h.db.Model(&model.ShortUrl{}).Where("uid = ?", "keepreal").Count(&remainingReal)
	if remainingLogs != 0 || remainingDemo != 0 {
		t.Fatalf("cleanup left demo rows: logs=%d links=%d", remainingLogs, remainingDemo)
	}
	if remainingReal != 1 {
		t.Fatalf("cleanup must keep non-demo links, got %d", remainingReal)
	}
	// Second cleanup is a no-op.
	if again := cleanup(); again.Data.Deleted != 0 {
		t.Fatalf("second cleanup deleted=%d want 0", again.Data.Deleted)
	}
}
