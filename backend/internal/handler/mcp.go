package handler

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// MCPHandler exposes DWZ short links to AI assistants over the Model Context
// Protocol (v1.32): a stateless JSON-RPC 2.0 endpoint at POST /mcp, guarded by
// the existing API-key authentication. Every tool maps to one API-key scope
// (`short_urls.create` / `short_urls.read` / `short_urls.update` /
// `analytics.read`) and is limited to the workspace owning the key.

const (
	mcpServerName    = "dwz-shorturl"
	mcpServerVersion = "1.32.0"
	mcpDefaultProto  = "2025-03-26"
	mcpMaxPerPage    = 50
)

// JSON-RPC 2.0 wire types.
type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  interface{}     `json:"result,omitempty"`
	Error   *mcpError       `json:"error,omitempty"`
}

type mcpTool struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"inputSchema"`
	Scope       string                 `json:"-"`
}

type mcpToolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type mcpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpToolResult struct {
	Content []mcpTextContent `json:"content"`
	IsError bool             `json:"isError,omitempty"`
}

// MCPHandler serves the MCP endpoint.
type MCPHandler struct {
	db       *gorm.DB
	shortSvc service.ShortUrlService
	statsSvc service.StatsService
}

func NewMCPHandler(db *gorm.DB, shortSvc service.ShortUrlService, statsSvc service.StatsService) *MCPHandler {
	return &MCPHandler{db: db, shortSvc: shortSvc, statsSvc: statsSvc}
}

// mcpTools is the tool catalogue advertised via tools/list.
func mcpTools() []mcpTool {
	obj := func(props map[string]interface{}, required ...string) map[string]interface{} {
		s := map[string]interface{}{
			"type":                 "object",
			"properties":           props,
			"additionalProperties": false,
		}
		if len(required) > 0 {
			s["required"] = required
		}
		return s
	}
	str := func(desc string) map[string]interface{} {
		return map[string]interface{}{"type": "string", "description": desc}
	}
	integer := func(desc string) map[string]interface{} {
		return map[string]interface{}{"type": "integer", "description": desc}
	}
	return []mcpTool{
		{
			Name:        "create_short_link",
			Description: "Create a short link in the API key's workspace and return its short URL.",
			Scope:       "short_urls.create",
			InputSchema: obj(map[string]interface{}{
				"long_url":    str("Destination URL (http/https)."),
				"custom_code": str("Optional custom short code."),
				"title":       str("Optional title (max 255 chars)."),
				"expire_days": integer("Optional expiry in days (0 = never expires)."),
				"notes":       str("Optional internal memo (max 500 chars, never shown publicly)."),
			}, "long_url"),
		},
		{
			Name:        "list_short_links",
			Description: "List short links in the API key's workspace with optional keyword/status filters.",
			Scope:       "short_urls.read",
			InputSchema: obj(map[string]interface{}{
				"page":     integer("Page number (default 1)."),
				"per_page": integer("Items per page (1-50, default 20)."),
				"keyword":  str("Match short code, target URL, title or notes."),
				"status":   integer("Filter by status: 1 enabled / 0 disabled / 2 expired."),
			}),
		},
		{
			Name:        "get_short_link",
			Description: "Get one short link by numeric id (including its short URL, clicks and settings).",
			Scope:       "short_urls.read",
			InputSchema: obj(map[string]interface{}{
				"id": integer("Short link numeric id."),
			}, "id"),
		},
		{
			Name:        "update_short_link",
			Description: "Update a short link's title, status, expiry or internal notes.",
			Scope:       "short_urls.update",
			InputSchema: obj(map[string]interface{}{
				"id":          integer("Short link numeric id."),
				"title":       str("New title."),
				"status":      integer("1 = enabled, 0 = disabled."),
				"expire_days": integer("Expiry in days (0 clears the expiry)."),
				"notes":       str("Internal memo (empty string clears it)."),
			}, "id"),
		},
		{
			Name:        "get_link_stats",
			Description: "Get click analytics for one short link (trend, referrers, devices, browsers, countries, provinces, cities).",
			Scope:       "analytics.read",
			InputSchema: obj(map[string]interface{}{
				"id": integer("Short link numeric id."),
			}, "id"),
		},
		{
			Name:        "get_workspace_overview",
			Description: "Get workspace-level totals: links, clicks, today's new links and today's clicks.",
			Scope:       "analytics.read",
			InputSchema: obj(map[string]interface{}{}),
		},
		{
			Name:        "list_domains",
			Description: "List custom domains bound to the API key's workspace.",
			Scope:       "short_urls.read",
			InputSchema: obj(map[string]interface{}{}),
		},
		{
			Name:        "list_bio_pages",
			Description: "List link-in-bio pages (public /bio/:slug profiles) in the API key's workspace.",
			Scope:       "short_urls.read",
			InputSchema: obj(map[string]interface{}{}),
		},
	}
}

func mcpHasScope(c *gin.Context, scope string) bool {
	raw, ok := c.Get("api_key_permissions")
	if !ok {
		return false
	}
	switch perms := raw.(type) {
	case []string:
		for _, p := range perms {
			if p == "*" || p == scope {
				return true
			}
		}
	case string:
		for _, p := range strings.Split(perms, ",") {
			p = strings.TrimSpace(p)
			if p == "*" || p == scope {
				return true
			}
		}
	}
	return false
}

// Handle is the POST /mcp JSON-RPC entry point.
func (h *MCPHandler) Handle(c *gin.Context) {
	body, err := c.GetRawData()
	if err != nil {
		c.JSON(http.StatusBadRequest, mcpResponse{JSONRPC: "2.0", Error: &mcpError{Code: -32700, Message: "parse error"}})
		return
	}
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "[") {
		c.JSON(http.StatusOK, mcpResponse{JSONRPC: "2.0", Error: &mcpError{Code: -32600, Message: "batch requests are not supported"}})
		return
	}
	var req mcpRequest
	if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
		c.JSON(http.StatusOK, mcpResponse{JSONRPC: "2.0", Error: &mcpError{Code: -32700, Message: "parse error"}})
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		c.JSON(http.StatusOK, mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32600, Message: "invalid request"}})
		return
	}
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"
	if isNotification {
		// notifications/initialized, notifications/cancelled … need no reply.
		c.Status(http.StatusAccepted)
		return
	}
	resp := mcpResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		proto := mcpDefaultProto
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 && json.Unmarshal(req.Params, &p) == nil {
			if v := strings.TrimSpace(p.ProtocolVersion); v != "" && len(v) <= 32 {
				proto = v
			}
		}
		resp.Result = map[string]interface{}{
			"protocolVersion": proto,
			"capabilities":    map[string]interface{}{"tools": map[string]interface{}{"listChanged": false}},
			"serverInfo":      map[string]interface{}{"name": mcpServerName, "version": mcpServerVersion},
			"instructions":    "DWZ short link tools. Use create_short_link to shorten URLs, list_short_links / get_short_link to inspect links, get_link_stats and get_workspace_overview for analytics.",
		}
	case "ping":
		resp.Result = map[string]interface{}{}
	case "tools/list":
		resp.Result = map[string]interface{}{"tools": mcpTools()}
	case "tools/call":
		result, rpcErr := h.callTool(c, req.Params)
		if rpcErr != nil {
			resp.Error = rpcErr
		} else {
			resp.Result = result
		}
	default:
		resp.Error = &mcpError{Code: -32601, Message: "method not found: " + req.Method}
	}
	c.JSON(http.StatusOK, resp)
}

func mcpToolError(msg string) *mcpToolResult {
	return &mcpToolResult{Content: []mcpTextContent{{Type: "text", Text: msg}}, IsError: true}
}

func mcpJSON(v interface{}) *mcpToolResult {
	b, err := json.Marshal(v)
	if err != nil {
		return mcpToolError("序列化结果失败：" + err.Error())
	}
	return &mcpToolResult{Content: []mcpTextContent{{Type: "text", Text: string(b)}}}
}

func (h *MCPHandler) callTool(c *gin.Context, rawParams json.RawMessage) (*mcpToolResult, *mcpError) {
	var params mcpToolCallParams
	if err := json.Unmarshal(rawParams, &params); err != nil || strings.TrimSpace(params.Name) == "" {
		return nil, &mcpError{Code: -32602, Message: "invalid params: tools/call requires name and arguments"}
	}
	var tool *mcpTool
	for _, t := range mcpTools() {
		if t.Name == params.Name {
			tt := t
			tool = &tt
			break
		}
	}
	if tool == nil {
		return nil, &mcpError{Code: -32602, Message: "unknown tool: " + params.Name}
	}
	if !mcpHasScope(c, tool.Scope) {
		return nil, &mcpError{Code: -32001, Message: "API Key 缺少所需权限：" + tool.Scope}
	}
	ws := apiKeyWorkspace(c)
	args := params.Arguments
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	shortSvc := h.shortSvc.WithWorkspace(ws)
	statsSvc := h.statsSvc.WithWorkspace(ws)

	switch params.Name {
	case "create_short_link":
		var in struct {
			LongURL    string `json:"long_url"`
			CustomCode string `json:"custom_code"`
			Title      string `json:"title"`
			ExpireDays int    `json:"expire_days"`
			Notes      string `json:"notes"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return mcpToolError("参数格式不正确：" + err.Error()), nil
		}
		if strings.TrimSpace(in.LongURL) == "" {
			return mcpToolError("long_url 不能为空"), nil
		}
		title := strings.TrimSpace(in.Title)
		if utf8.RuneCountInString(title) > 255 {
			return mcpToolError("title 不能超过 255 个字符"), nil
		}
		notes, err := normalizeLinkNotes(in.Notes)
		if err != nil {
			return mcpToolError(err.Error()), nil
		}
		rec, err := shortSvc.Create(in.LongURL, strings.TrimSpace(in.CustomCode), in.ExpireDays, nil, nil, "mcp", c.ClientIP(), "", service.LinkOptions{Notes: notes})
		if err != nil {
			return mcpToolError(err.Error()), nil
		}
		if title != "" {
			if updated, uerr := shortSvc.Update(rec.ID, "", title, nil, nil, nil, nil, nil); uerr == nil {
				rec = updated
			} else {
				return mcpToolError("短链已创建，但设置标题失败：" + uerr.Error()), nil
			}
		}
		return mcpJSON(mcpLinkView(rec)), nil
	case "list_short_links":
		var in struct {
			Page    int    `json:"page"`
			PerPage int    `json:"per_page"`
			Keyword string `json:"keyword"`
			Status  *int   `json:"status"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return mcpToolError("参数格式不正确：" + err.Error()), nil
		}
		if in.Page <= 0 {
			in.Page = 1
		}
		if in.PerPage <= 0 {
			in.PerPage = 20
		}
		if in.PerPage > mcpMaxPerPage {
			in.PerPage = mcpMaxPerPage
		}
		filters := repository.ShortUrlFilters{Keyword: strings.TrimSpace(in.Keyword)}
		if in.Status != nil {
			v := *in.Status
			if v < 0 || v > 2 {
				return mcpToolError("status 仅支持 1（启用）/ 0（禁用）/ 2（已过期）"), nil
			}
			s8 := int8(v)
			filters.Status = &s8
		}
		links, total, err := shortSvc.List(in.Page, in.PerPage, filters)
		if err != nil {
			return mcpToolError("查询短链失败：" + err.Error()), nil
		}
		items := make([]map[string]interface{}, 0, len(links))
		for i := range links {
			items = append(items, mcpLinkView(&links[i]))
		}
		return mcpJSON(map[string]interface{}{"total": total, "page": in.Page, "per_page": in.PerPage, "items": items}), nil
	case "get_short_link":
		var in struct {
			ID uint64 `json:"id"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.ID == 0 {
			return mcpToolError("id 必须为正整数"), nil
		}
		rec, err := shortSvc.GetByID(in.ID)
		if err != nil {
			return mcpToolError("未找到该短链"), nil
		}
		return mcpJSON(mcpLinkView(rec)), nil
	case "update_short_link":
		var in struct {
			ID         uint64  `json:"id"`
			Title      *string `json:"title"`
			Status     *int8   `json:"status"`
			ExpireDays *int    `json:"expire_days"`
			Notes      *string `json:"notes"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.ID == 0 {
			return mcpToolError("id 必须为正整数"), nil
		}
		title := ""
		if in.Title != nil {
			title = strings.TrimSpace(*in.Title)
			if utf8.RuneCountInString(title) > 255 {
				return mcpToolError("title 不能超过 255 个字符"), nil
			}
		}
		if in.Status != nil && *in.Status != 0 && *in.Status != 1 {
			return mcpToolError("status 仅支持 1（启用）/ 0（禁用）"), nil
		}
		var opts []service.LinkUpdateOptions
		if in.Notes != nil {
			notes, err := normalizeLinkNotes(*in.Notes)
			if err != nil {
				return mcpToolError(err.Error()), nil
			}
			opts = append(opts, service.LinkUpdateOptions{NotesSet: true, Notes: notes})
		}
		rec, err := shortSvc.Update(in.ID, "", title, in.ExpireDays, in.Status, nil, nil, nil, opts...)
		if err != nil {
			return mcpToolError(err.Error()), nil
		}
		return mcpJSON(mcpLinkView(rec)), nil
	case "get_link_stats":
		var in struct {
			ID uint64 `json:"id"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.ID == 0 {
			return mcpToolError("id 必须为正整数"), nil
		}
		stats, err := statsSvc.LinkStats(in.ID)
		if err != nil {
			return mcpToolError("查询统计失败：" + err.Error()), nil
		}
		return mcpJSON(stats), nil
	case "get_workspace_overview":
		overview, err := statsSvc.Overview()
		if err != nil {
			return mcpToolError("查询概览失败：" + err.Error()), nil
		}
		return mcpJSON(overview), nil
	case "list_domains":
		if h.db == nil {
			return mcpToolError("数据库不可用"), nil
		}
		rows := make([]model.Domain, 0)
		if err := h.db.Where("workspace_id = ?", ws).Order("priority ASC, id ASC").Find(&rows).Error; err != nil {
			return mcpToolError("查询域名失败：" + err.Error()), nil
		}
		out := make([]map[string]interface{}, 0, len(rows))
		for _, d := range rows {
			out = append(out, map[string]interface{}{
				"id": d.ID, "domain": d.Domain, "scheme": d.Scheme, "name": d.Name, "status": d.Status,
			})
		}
		return mcpJSON(map[string]interface{}{"items": out}), nil
	case "list_bio_pages":
		if h.db == nil {
			return mcpToolError("数据库不可用"), nil
		}
		pages := make([]model.BioPage, 0)
		if err := h.db.Where("workspace_id = ? AND member_id = 0", ws).Order("id DESC").Find(&pages).Error; err != nil {
			return mcpToolError("查询个人主页失败：" + err.Error()), nil
		}
		out := make([]map[string]interface{}, 0, len(pages))
		for _, p := range pages {
			out = append(out, map[string]interface{}{
				"id": p.ID, "slug": p.Slug, "title": p.Title, "published": p.Published,
				"views": p.Views, "path": "/bio/" + p.Slug,
			})
		}
		return mcpJSON(map[string]interface{}{"items": out}), nil
	}
	return nil, &mcpError{Code: -32602, Message: "unknown tool: " + params.Name}
}

// mcpLinkView is the compact link representation returned to AI clients.
func mcpLinkView(r *model.ShortUrl) map[string]interface{} {
	if r == nil {
		return nil
	}
	out := map[string]interface{}{
		"id":         r.ID,
		"uid":        r.UID,
		"short_url":  r.ShortURL,
		"long_url":   r.LongURL,
		"title":      r.Title,
		"status":     r.Status,
		"clicks":     r.Clicks,
		"notes":      r.Notes,
		"created_at": r.CreatedAt,
		"updated_at": r.UpdatedAt,
	}
	if r.ExpireAt != nil {
		out["expire_at"] = r.ExpireAt
	}
	return out
}
