package handler

import (
	"net/http"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type guardedConfigSvc struct {
	*fakeConfigService
	entry *model.SystemConfigHistory
}

func (g *guardedConfigSvc) HistoryByID(uint64) (*model.SystemConfigHistory, error) {
	return g.entry, nil
}

func TestBatchUpdateMandatory2FARequiresOperatorTOTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeConfigService{}
	h := NewConfigHandler(svc, nil).WithTotpChecker(func(uint64) (bool, error) { return false, nil })
	c, w := configTestContext(http.MethodPut, "/admin/api/configs", `{"configs":[{"config_key":"security.admin_require_2fa","config_value":"true"}]}`, nil)
	h.BatchUpdate(c)
	if w.Code != http.StatusUnprocessableEntity || svc.lastBatch != nil {
		t.Fatalf("un-enrolled operator must be rejected: status=%d saved=%v body=%s", w.Code, svc.lastBatch, w.Body.String())
	}

	h = NewConfigHandler(svc, nil).WithTotpChecker(func(uint64) (bool, error) { return true, nil })
	c, w = configTestContext(http.MethodPut, "/admin/api/configs", `{"configs":[{"config_key":"security.admin_require_2fa","config_value":"true"}]}`, nil)
	h.BatchUpdate(c)
	if w.Code != http.StatusOK || len(svc.lastBatch) != 1 || svc.lastBatch[0].ConfigKey != service.KeyAdminRequire2FA {
		t.Fatalf("enrolled operator should enable policy: status=%d saved=%v body=%s", w.Code, svc.lastBatch, w.Body.String())
	}
}

func TestBatchUpdateDisablingMandatory2FADoesNotRequireTOTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeConfigService{}
	h := NewConfigHandler(svc, nil).WithTotpChecker(func(uint64) (bool, error) { return false, nil })
	c, w := configTestContext(http.MethodPut, "/admin/api/configs", `{"configs":[{"config_key":"security.admin_require_2fa","config_value":"false"}]}`, nil)
	h.BatchUpdate(c)
	if w.Code != http.StatusOK {
		t.Fatalf("disabling policy must stay possible: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestRollbackMandatory2FARequiresOperatorTOTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &guardedConfigSvc{
		fakeConfigService: &fakeConfigService{rollbackCfg: &model.SystemConfig{ConfigKey: service.KeyAdminRequire2FA, ConfigValue: "true"}},
		entry:             &model.SystemConfigHistory{ID: 9, ConfigKey: service.KeyAdminRequire2FA, OldValue: "true", NewValue: "false"},
	}
	params := gin.Params{{Key: "id", Value: "9"}}

	h := NewConfigHandler(svc, nil).WithTotpChecker(func(uint64) (bool, error) { return false, nil })
	c, w := configTestContext(http.MethodPost, "/admin/api/configs/history/9/rollback", "", params)
	h.RollbackHistory(c)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("rollback enabling 2FA without TOTP must be rejected: status=%d body=%s", w.Code, w.Body.String())
	}

	h = NewConfigHandler(svc, nil).WithTotpChecker(func(uint64) (bool, error) { return true, nil })
	c, w = configTestContext(http.MethodPost, "/admin/api/configs/history/9/rollback", "", params)
	h.RollbackHistory(c)
	if w.Code != http.StatusOK {
		t.Fatalf("rollback with enrolled operator should pass: status=%d body=%s", w.Code, w.Body.String())
	}
}
