package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// F7：统计导出与审计导出此前各写一份引号转义，只有短链导出做了公式防护。
// 链接标题、User-Agent 都是攻击者可控内容，导出后一打开就是公式执行。
// 这里直接跑两个导出的 handler，断言危险单元格被前缀单引号中和。
func (f *fakeStatsForExport) WithWorkspace(uint64) service.StatsService { return f }

func TestStatsExportNeutralisesFormulaCells(t *testing.T) {
	h := NewStatsHandler(&fakeStatsForExport{})
	router := gin.New()
	router.GET("/admin/api/stats/export", h.Export)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/api/stats/export?granularity=day", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `"'=1+1"`) {
		t.Errorf("标题为公式时未被中和：\n%s", body)
	}
	if !strings.Contains(body, `"'=HYPERLINK(`) {
		t.Errorf("目标地址为公式时未被中和：\n%s", body)
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "text/csv") {
		t.Errorf("content-type = %q", w.Header().Get("Content-Type"))
	}
}

// 审计导出的 IP / User-Agent / detail 全部来自请求头与请求体，同样是攻击者可写的。
func TestAuditExportNeutralisesFormulaCells(t *testing.T) {
	svc := &fakeAuditForExport{logs: []model.AuditLog{{
		ID:         1,
		Action:     "=cmd",
		Resource:   "user",
		ResourceID: "@1",
		IP:         "=1+1",
		UserAgent:  "+SUM(A1:A2)",
		Detail:     detailPtr(`{"x":"=2+2"}`),
		CreatedAt:  time.Unix(1700000000, 0),
	}}}
	h := NewAuditHandler(svc)
	router := gin.New()
	router.GET("/admin/api/audit-logs/export", h.Export)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/api/audit-logs/export", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	// detail 是 JSON，首字符是 "{"，不需要前缀；但编码必须合法（引号成对转义）。
	for _, want := range []string{"'=cmd", "'@1", "'=1+1", "'+SUM(A1:A2)", `"{""x"":""=2+2""}"`} {
		if !strings.Contains(body, want) {
			t.Errorf("审计导出缺少中和后的单元格 %q：\n%s", want, body)
		}
	}
}

func detailPtr(s string) *json.RawMessage {
	raw := json.RawMessage(s)
	return &raw
}

type fakeStatsForExport struct{}

func (f *fakeStatsForExport) Overview() (*service.OverviewResult, error) {
	return &service.OverviewResult{TotalUrls: 1, TotalClicks: 2}, nil
}
func (f *fakeStatsForExport) Trend(string, *time.Time, *time.Time) ([]service.TrendPoint, error) {
	return []service.TrendPoint{{Label: "2026-01-01", Clicks: 1}}, nil
}
func (f *fakeStatsForExport) TopN(int, *time.Time, *time.Time) ([]model.ShortUrl, error) {
	return []model.ShortUrl{
		{UID: "abc123", Title: "=1+1", LongURL: "=HYPERLINK(\"http://evil\")", Clicks: 3},
	}, nil
}
func (f *fakeStatsForExport) Recent(int) ([]model.ShortUrl, error) { return nil, nil }
func (f *fakeStatsForExport) LinkStats(uint64) (*service.LinkStatsResult, error) {
	return &service.LinkStatsResult{}, nil
}
func (f *fakeStatsForExport) Countries(int) ([]service.TrendPoint, error) { return nil, nil }
func (f *fakeStatsForExport) Provinces(int) ([]service.TrendPoint, error) { return nil, nil }
func (f *fakeStatsForExport) Cities(int) ([]service.TrendPoint, error)    { return nil, nil }
func (f *fakeStatsForExport) SharedLinkStats(string) (*service.SharedLinkStatsResult, error) {
	return nil, nil
}
func (f *fakeStatsForExport) ReferrerTypes(int) ([]service.TrendPoint, error) { return nil, nil }
func (f *fakeStatsForExport) UTMStats(*time.Time, *time.Time, int) (*service.UTMStatsResult, error) {
	return &service.UTMStatsResult{}, nil
}
func (f *fakeStatsForExport) Clicks(service.ClickFilter) ([]service.ClickRecord, int64, error) {
	return nil, 0, nil
}

type fakeAuditForExport struct {
	logs []model.AuditLog
}

func (f *fakeAuditForExport) Log(*uint64, string, string, string, string, string, string) error {
	return nil
}
func (f *fakeAuditForExport) List(page, perPage int, _ repository.AuditFilters) ([]model.AuditLog, int64, error) {
	if page > 1 {
		return nil, int64(len(f.logs)), nil
	}
	return f.logs, int64(len(f.logs)), nil
}
func (f *fakeAuditForExport) GetByID(uint64) (*model.AuditLog, error) { return nil, nil }
func (f *fakeAuditForExport) Anomalies() ([]service.AuditAnomaly, error) {
	return nil, nil
}
func (f *fakeAuditForExport) WithLogger(*zap.Logger) service.AuditService { return f }
func (f *fakeAuditForExport) WithDB(*gorm.DB) service.AuditService        { return f }
