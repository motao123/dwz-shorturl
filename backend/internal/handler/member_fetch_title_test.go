package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type fetchTitleSvc struct {
	service.MemberApiService
	title string
	err   error
}

func (s *fetchTitleSvc) FetchTitle(string) (string, error) { return s.title, s.err }

func fetchTitleRouter(svc *fetchTitleSvc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/member/api/links/fetch-title", NewMemberApiHandler(svc).FetchTitle)
	return r
}

func doFetchTitle(r *gin.Engine, url string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/member/api/links/fetch-title", strings.NewReader(`{"url":"`+url+`"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func TestMemberFetchTitleMapsErrorsAndSuccess(t *testing.T) {
	svc := &fetchTitleSvc{title: "冷行日记"}
	w := doFetchTitle(fetchTitleRouter(svc), "https://lenghang.com")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"title":"冷行日记"`) {
		t.Fatalf("success = %d %s", w.Code, w.Body.String())
	}

	svc.err = &service.TitleFetchError{HTTPStatus: http.StatusGatewayTimeout, Message: "目标网站响应超时，请稍后重试或手动填写标题"}
	w = doFetchTitle(fetchTitleRouter(svc), "https://lenghang.com")
	if w.Code != http.StatusGatewayTimeout || !strings.Contains(w.Body.String(), "响应超时") || strings.Contains(w.Body.String(), "context deadline") {
		t.Fatalf("timeout = %d %s", w.Code, w.Body.String())
	}

	svc.err = &service.TitleFetchError{HTTPStatus: http.StatusUnprocessableEntity, Message: "未找到页面标题，请手动填写"}
	w = doFetchTitle(fetchTitleRouter(svc), "https://example.com")
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "未找到页面标题") {
		t.Fatalf("no title = %d %s", w.Code, w.Body.String())
	}

	svc.err = service.ErrURLInvalid
	w = doFetchTitle(fetchTitleRouter(svc), "https://example.com")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "链接格式不正确") {
		t.Fatalf("validation = %d %s", w.Code, w.Body.String())
	}

	svc.err = errors.New("unexpected internal failure")
	w = doFetchTitle(fetchTitleRouter(svc), "https://example.com")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("other error = %d %s", w.Code, w.Body.String())
	}
}
