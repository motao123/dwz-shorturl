package service

import "testing"

// The cron service emits lifecycle webhook events (link.expired /
// link.health_broken) through an optional hook wired by main. An unset hook
// must be a silent no-op and workspace 0 must fall back to the default tenant.
func TestCronEmitWebhookHook(t *testing.T) {
	svc := &CronService{}
	svc.emitWebhook(1, "link.expired", nil) // nil hook: must not panic

	var gotWS uint64
	var gotEvent string
	var gotPayload map[string]interface{}
	svc.SetWebhookDispatchHook(func(ws uint64, event string, payload map[string]interface{}) {
		gotWS, gotEvent, gotPayload = ws, event, payload
	})

	svc.emitWebhook(0, "link.expired", map[string]interface{}{"uid": "abc123"})
	if gotWS != DefaultWorkspaceID || gotEvent != "link.expired" || gotPayload["uid"] != "abc123" {
		t.Fatalf("workspace 0 must fall back to default: ws=%d event=%q payload=%v", gotWS, gotEvent, gotPayload)
	}

	svc.emitWebhook(7, "link.health_broken", map[string]interface{}{"uid": "xyz"})
	if gotWS != 7 || gotEvent != "link.health_broken" {
		t.Fatalf("explicit workspace/event not forwarded: ws=%d event=%q", gotWS, gotEvent)
	}

	svc.SetWebhookDispatchHook(nil)
	svc.emitWebhook(1, "link.expired", nil) // cleared hook: must not panic
}
