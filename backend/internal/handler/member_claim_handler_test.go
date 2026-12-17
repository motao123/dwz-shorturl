package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// F1: the claim endpoint must reject legacy uid-only payloads and entries
// missing either half of the credential before touching the service.
func TestMemberClaimRejectsLegacyAndIncompletePayloads(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &MemberApiHandler{} // svc nil: validation must fail before any service call
	router := gin.New()
	router.POST("/member/api/links/claim", func(c *gin.Context) {
		c.Set("member_id", uint64(42))
		h.ClaimLinks(c)
	})

	cases := []struct {
		name string
		body string
	}{
		{"legacy uids-only payload", `{"uids":["abc123"]}`},
		{"empty links", `{"links":[]}`},
		{"missing token", `{"links":[{"uid":"abc123"}]}`},
		{"blank token", `{"links":[{"uid":"abc123","claim_token":"   "}]}`},
		{"missing uid", `{"links":[{"claim_token":"deadbeef"}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/member/api/links/claim", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
			}
			var env struct {
				Code int    `json:"code"`
				Msg  string `json:"msg"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env.Code == 0 {
				t.Fatalf("expected validation error envelope, got %s", w.Body.String())
			}
		})
	}
}
