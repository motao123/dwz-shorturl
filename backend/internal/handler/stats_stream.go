package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// ClickStreamChannel is the Redis Pub/Sub channel carrying human click events
// for the realtime analytics stream (v1.17). Publishers: the Go ClickQueue
// (main.go) and the PHP do.php path (record_click_analytics). Subscribers: one
// per connected admin console on GET /admin/api/stats/stream.
const ClickStreamChannel = "dwz:clicks"

type clickStreamEvent struct {
	WorkspaceID uint64 `json:"workspace_id"`
	UID         string `json:"uid"`
	ShortURL    string `json:"short_url"`
	At          int64  `json:"at"`
}

// Stream serves a Server-Sent Events feed of realtime clicks for the request
// workspace. Events are read from Redis Pub/Sub (no per-connection DB polling);
// the stream is idle-friendly (heartbeat every 20s) and stops as soon as the
// client disconnects. X-Accel-Buffering: no makes nginx flush chunks
// immediately instead of buffering the whole response.
func (h *StatsHandler) Stream(c *gin.Context) {
	if h.rdb == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "实时分析流不可用：未配置 Redis")
		return
	}
	ws := workspaceID(c)
	if ws == 0 {
		ws = service.DefaultWorkspaceID
	}
	ctx := c.Request.Context()
	pubsub := h.rdb.Subscribe(ctx, ClickStreamChannel)
	defer func() { _ = pubsub.Close() }()

	// Wait for the subscription confirmation before announcing ready, otherwise
	// clicks fired right after the console connects could be missed.
	confirmCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_, err := pubsub.Receive(confirmCtx)
	cancel()
	if err != nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "实时分析流订阅失败")
		return
	}

	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-transform")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	c.Writer.Flush()

	flush := func() { c.Writer.Flush() }
	writeEvent := func(event string, payload interface{}) bool {
		data, mErr := json.Marshal(payload)
		if mErr != nil {
			return false
		}
		if _, wErr := fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, data); wErr != nil {
			return false
		}
		flush()
		return true
	}

	writeEvent("ready", gin.H{"workspace_id": ws, "channel": ClickStreamChannel})

	messages := pubsub.Channel()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			if _, wErr := fmt.Fprint(c.Writer, ": ping\n\n"); wErr != nil {
				return
			}
			flush()
		case msg, ok := <-messages:
			if !ok {
				return
			}
			var evt clickStreamEvent
			if err := json.Unmarshal([]byte(msg.Payload), &evt); err != nil || evt.UID == "" {
				continue
			}
			evtWS := evt.WorkspaceID
			if evtWS == 0 {
				evtWS = service.DefaultWorkspaceID
			}
			if evtWS != ws {
				continue
			}
			if !writeEvent("click", gin.H{
				"uid":       evt.UID,
				"short_url": evt.ShortURL,
				"at":        evt.At,
			}) {
				return
			}
		}
	}
}
