package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
)

func newMCPTestApp(t *testing.T, perms []string) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if config.Get() == nil {
		path := filepath.Join(t.TempDir(), "config.yaml")
		body := "jwt:\n  secret: test-secret-for-unit-tests-only\n  member_secret: test-member-secret-for-unit-tests\npublic:\n  base_url: http://example.test\n"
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
	shortRepo := repository.NewShortUrlRepo(db)
	shortSvc := service.NewShortUrlService(shortRepo, rdb, db, nil, repository.NewDomainRepo(db), nil)
	statsSvc := service.NewStatsService(shortRepo, db)
	h := NewMCPHandler(db, shortSvc, statsSvc)
	r := gin.New()
	r.POST("/mcp", func(c *gin.Context) {
		c.Set("api_key_id", uint64(1))
		c.Set("api_key_workspace", uint64(service.DefaultWorkspaceID))
		c.Set("api_key_permissions", perms)
		c.Next()
	}, h.Handle)
	return r, db
}

type mcpTestEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func mcpPost(t *testing.T, r *gin.Engine, body string) (*httptest.ResponseRecorder, mcpTestEnvelope) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var env mcpTestEnvelope
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
	}
	return rec, env
}

type mcpToolCallOut struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

func TestMCPInitializeListAndPing(t *testing.T) {
	r, _ := newMCPTestApp(t, []string{"short_urls.read"})

	rec, env := mcpPost(t, r, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("initialize failed: %d %s", rec.Code, rec.Body.String())
	}
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools map[string]interface{} `json:"tools"`
		} `json:"capabilities"`
		ServerInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(env.Result, &init); err != nil {
		t.Fatalf("decode initialize: %v", err)
	}
	if init.ProtocolVersion != "2025-06-18" || init.ServerInfo.Name != "dwz-shorturl" || init.ServerInfo.Version == "" || init.Capabilities.Tools == nil {
		t.Fatalf("unexpected initialize result: %+v", init)
	}

	// Notification without id -> 202 with empty body.
	note, _ := mcpPost(t, r, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if note.Code != http.StatusAccepted || note.Body.Len() != 0 {
		t.Fatalf("notification = %d body=%q", note.Code, note.Body.String())
	}

	// ping
	_, ping := mcpPost(t, r, `{"jsonrpc":"2.0","id":"p1","method":"ping"}`)
	if ping.Error != nil || string(ping.Result) != "{}" {
		t.Fatalf("ping = %+v result=%s", ping.Error, ping.Result)
	}

	// tools/list advertises all v1.32 tools.
	_, list := mcpPost(t, r, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if list.Error != nil {
		t.Fatalf("tools/list error: %+v", list.Error)
	}
	var tools struct {
		Tools []struct {
			Name        string                 `json:"name"`
			Description string                 `json:"description"`
			InputSchema map[string]interface{} `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(list.Result, &tools); err != nil {
		t.Fatalf("decode tools: %v", err)
	}
	want := map[string]bool{
		"create_short_link": false, "list_short_links": false, "get_short_link": false,
		"update_short_link": false, "get_link_stats": false, "get_workspace_overview": false,
		"list_domains": false, "list_bio_pages": false,
	}
	for _, tool := range tools.Tools {
		if _, ok := want[tool.Name]; ok {
			want[tool.Name] = true
		}
		if tool.Description == "" || len(tool.InputSchema) == 0 {
			t.Errorf("tool %s missing description/schema", tool.Name)
		}
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("tools/list missing %s", name)
		}
	}

	// Unknown method -> JSON-RPC -32601; invalid JSON -> -32700.
	_, unknown := mcpPost(t, r, `{"jsonrpc":"2.0","id":3,"method":"resources/list"}`)
	if unknown.Error == nil || unknown.Error.Code != -32601 {
		t.Errorf("unknown method = %+v", unknown.Error)
	}
	_, broken := mcpPost(t, r, `{not json`)
	if broken.Error == nil || broken.Error.Code != -32700 {
		t.Errorf("parse error = %+v", broken.Error)
	}
}

func TestMCPToolCallsScopeAndWorkspaceScoping(t *testing.T) {
	r, db := newMCPTestApp(t, []string{"short_urls.create", "short_urls.read"})

	// create_short_link with granted scope.
	rec, env := mcpPost(t, r, `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"create_short_link","arguments":{"long_url":"https://93.184.216.34/mcp-demo","title":"MCP 创建","notes":"由 AI 创建","expire_days":7}}}`)
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("tools/call create failed: %d %s", rec.Code, rec.Body.String())
	}
	var out mcpToolCallOut
	if err := json.Unmarshal(env.Result, &out); err != nil || out.IsError || len(out.Content) != 1 {
		t.Fatalf("create result = %s err=%v", env.Result, err)
	}
	var created map[string]interface{}
	if err := json.Unmarshal([]byte(out.Content[0].Text), &created); err != nil {
		t.Fatalf("decode tool text: %v (%s)", err, out.Content[0].Text)
	}
	if created["title"] != "MCP 创建" || created["notes"] != "由 AI 创建" || created["short_url"] == "" || created["uid"] == "" {
		t.Errorf("unexpected created link output: %+v", created)
	}
	var row model.ShortUrl
	if err := db.Where("uid = ?", created["uid"]).First(&row).Error; err != nil {
		t.Fatalf("created link missing in db: %v", err)
	}
	if row.Source != "mcp" || row.Title != "MCP 创建" || row.Notes != "由 AI 创建" || row.ExpireAt == nil {
		t.Errorf("db row = %+v", row)
	}

	// list_short_links finds it via keyword.
	_, listEnv := mcpPost(t, r, `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"list_short_links","arguments":{"keyword":"mcp-demo","per_page":5}}}`)
	var listOut mcpToolCallOut
	_ = json.Unmarshal(listEnv.Result, &listOut)
	if listOut.IsError || len(listOut.Content) != 1 {
		t.Fatalf("list result = %s", listEnv.Result)
	}
	var listed struct {
		Total int64                    `json:"total"`
		Items []map[string]interface{} `json:"items"`
	}
	_ = json.Unmarshal([]byte(listOut.Content[0].Text), &listed)
	if listed.Total != 1 || len(listed.Items) != 1 || listed.Items[0]["uid"] != created["uid"] {
		t.Errorf("list output = %+v", listed)
	}

	// get_short_link by id.
	idFloat, _ := created["id"].(float64)
	_, getEnv := mcpPost(t, r, `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"get_short_link","arguments":{"id":`+jsonInt(uint64(idFloat))+`}}}`)
	var getOut mcpToolCallOut
	_ = json.Unmarshal(getEnv.Result, &getOut)
	if getOut.IsError || !strings.Contains(getOut.Content[0].Text, `"uid":"`+created["uid"].(string)+`"`) {
		t.Errorf("get output = %s", getEnv.Result)
	}

	// Tools whose scope the key lacks are refused with -32001.
	for _, call := range []string{
		`{"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"update_short_link","arguments":{"id":1,"status":0}}}`,
		`{"jsonrpc":"2.0","id":14,"method":"tools/call","params":{"name":"get_link_stats","arguments":{"id":1}}}`,
		`{"jsonrpc":"2.0","id":15,"method":"tools/call","params":{"name":"get_workspace_overview","arguments":{}}}`,
	} {
		_, denied := mcpPost(t, r, call)
		if denied.Error == nil || denied.Error.Code != -32001 {
			t.Errorf("missing scope should be refused: %s -> %+v", call, denied.Error)
		}
	}

	// Tool execution errors are reported in-band (isError=true), not as RPC errors.
	_, badURL := mcpPost(t, r, `{"jsonrpc":"2.0","id":16,"method":"tools/call","params":{"name":"create_short_link","arguments":{"long_url":"javascript:alert(1)"}}}`)
	var badOut mcpToolCallOut
	_ = json.Unmarshal(badURL.Result, &badOut)
	if badURL.Error != nil || !badOut.IsError || len(badOut.Content) != 1 {
		t.Errorf("invalid url call = %+v result=%s", badURL.Error, badURL.Result)
	}

	// Unknown tool -> -32602.
	_, unknownTool := mcpPost(t, r, `{"jsonrpc":"2.0","id":17,"method":"tools/call","params":{"name":"delete_everything","arguments":{}}}`)
	if unknownTool.Error == nil || unknownTool.Error.Code != -32602 {
		t.Errorf("unknown tool = %+v", unknownTool.Error)
	}
}

func TestMCPWildcardScopeTools(t *testing.T) {
	r, _ := newMCPTestApp(t, []string{"*"})
	_, env := mcpPost(t, r, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_short_link","arguments":{"long_url":"https://93.184.216.34/mcp-wild"}}}`)
	var out mcpToolCallOut
	_ = json.Unmarshal(env.Result, &out)
	if out.IsError {
		t.Fatalf("wildcard create failed: %s", env.Result)
	}
	var created map[string]interface{}
	_ = json.Unmarshal([]byte(out.Content[0].Text), &created)
	id := uint64(created["id"].(float64))

	// Wildcard allows updating, stats and the workspace-level tools.
	_, upd := mcpPost(t, r, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"update_short_link","arguments":{"id":`+jsonInt(id)+`,"status":0,"notes":"已暂停"}}}`)
	var updOut mcpToolCallOut
	_ = json.Unmarshal(upd.Result, &updOut)
	if updOut.IsError || !strings.Contains(updOut.Content[0].Text, `"status":0`) || !strings.Contains(updOut.Content[0].Text, `"notes":"已暂停"`) {
		t.Errorf("update output = %s", upd.Result)
	}
	for _, name := range []string{"get_link_stats", "get_workspace_overview", "list_domains", "list_bio_pages"} {
		args := "{}"
		if name == "get_link_stats" {
			args = `{"id":` + jsonInt(id) + `}`
		}
		_, res := mcpPost(t, r, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`)
		var toolOut mcpToolCallOut
		_ = json.Unmarshal(res.Result, &toolOut)
		if res.Error != nil || toolOut.IsError || len(toolOut.Content) != 1 {
			t.Errorf("tool %s failed: err=%+v result=%s", name, res.Error, res.Result)
		}
	}
}

func jsonInt(v uint64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
