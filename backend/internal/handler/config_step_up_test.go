package handler

import (
	"net/http"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

func TestBatchUpdateStepUpPolicyRequiresOperatorTOTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeConfigService{}
	h := NewConfigHandler(svc, nil).WithTotpChecker(func(uint64) (bool, error) { return false, nil })
	c, w := configTestContext(http.MethodPut, "/admin/api/configs", `{"configs":[{"config_key":"security.admin_step_up","config_value":"true"}]}`, nil)
	h.BatchUpdate(c)
	if w.Code != http.StatusUnprocessableEntity || svc.lastBatch != nil {
		t.Fatalf("un-enrolled operator must be rejected: status=%d saved=%v body=%s", w.Code, svc.lastBatch, w.Body.String())
	}

	h = NewConfigHandler(svc, nil).WithTotpChecker(func(uint64) (bool, error) { return true, nil })
	c, w = configTestContext(http.MethodPut, "/admin/api/configs", `{"configs":[{"config_key":"security.admin_step_up","config_value":"true"}]}`, nil)
	h.BatchUpdate(c)
	if w.Code != http.StatusOK || len(svc.lastBatch) != 1 || svc.lastBatch[0].ConfigKey != service.KeyAdminStepUp {
		t.Fatalf("enrolled operator should enable step-up: status=%d saved=%v body=%s", w.Code, svc.lastBatch, w.Body.String())
	}
}

func TestBatchUpdateDisablingStepUpPolicyDoesNotRequireTOTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeConfigService{}
	h := NewConfigHandler(svc, nil).WithTotpChecker(func(uint64) (bool, error) { return false, nil })
	c, w := configTestContext(http.MethodPut, "/admin/api/configs", `{"configs":[{"config_key":"security.admin_step_up","config_value":"false"}]}`, nil)
	h.BatchUpdate(c)
	if w.Code != http.StatusOK {
		t.Fatalf("disabling step-up must stay possible: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestRollbackStepUpPolicyRequiresOperatorTOTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &guardedConfigSvc{
		fakeConfigService: &fakeConfigService{rollbackCfg: &model.SystemConfig{ConfigKey: service.KeyAdminStepUp, ConfigValue: "true"}},
		entry:             &model.SystemConfigHistory{ID: 11, ConfigKey: service.KeyAdminStepUp, OldValue: "true", NewValue: "false"},
	}
	params := gin.Params{{Key: "id", Value: "11"}}

	h := NewConfigHandler(svc, nil).WithTotpChecker(func(uint64) (bool, error) { return false, nil })
	c, w := configTestContext(http.MethodPost, "/admin/api/configs/history/11/rollback", "", params)
	h.RollbackHistory(c)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("rollback enabling step-up without TOTP must be rejected: status=%d body=%s", w.Code, w.Body.String())
	}

	h = NewConfigHandler(svc, nil).WithTotpChecker(func(uint64) (bool, error) { return true, nil })
	c, w = configTestContext(http.MethodPost, "/admin/api/configs/history/11/rollback", "", params)
	h.RollbackHistory(c)
	if w.Code != http.StatusOK {
		t.Fatalf("rollback with enrolled operator should pass: status=%d body=%s", w.Code, w.Body.String())
	}
}
