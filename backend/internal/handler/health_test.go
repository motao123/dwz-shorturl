package handler

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// closedDB returns a *gorm.DB whose pool is already closed, so the ping in the
// health handler fails deterministically without needing a live MySQL.
func closedDB(t *testing.T) *gorm.DB {
	t.Helper()
	raw, err := sql.Open("mysql", "u:p@tcp(127.0.0.1:1)/db")
	if err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}),
		&gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// The probe used to answer 200 no matter what, so an orchestrator reading the
// status code always believed a service whose DB was gone was healthy — the
// only signal was a nested block inside the body, plus connection-pool counters
// and raw Redis error text exposed to anyone on the internet.
func TestHealthReflectsDBCheckInStatusCode(t *testing.T) {
	gin.SetMode(gin.TestMode)

	h := &RedirectHandler{db: closedDB(t)}

	router := gin.New()
	router.GET("/health", h.Health)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 when the DB handle is unusable", rec.Code)
	}
	body := rec.Body.String()
	if body != `{"status":"degraded"}` {
		t.Fatalf("body = %s, want the minimal degraded payload (no internals)", body)
	}
}

// No internal detail may leak from the unauthenticated probe: pool counters
// and driver/Redis error strings were all in there before.
func TestHealthBodyCarriesNoInternals(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &RedirectHandler{}
	router := gin.New()
	router.GET("/health", h.Health)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 when no dependency is configured", rec.Code)
	}
	if got := rec.Body.String(); got != `{"status":"ok"}` {
		t.Fatalf("body = %s, want {\"status\":\"ok\"}", got)
	}
}
