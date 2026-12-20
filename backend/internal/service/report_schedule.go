package service

import (
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"

	"gorm.io/gorm"
)

// Scheduled analytics e-mail reports (v1.20).
//
// An admin defines a schedule (daily / weekly / monthly) with up to 10
// recipients. The cron task "send_report_schedules" picks due enabled rows,
// builds a summary for the schedule's workspace (overview + trend + top links +
// geography + referrer types) and enqueues one e-mail per recipient through the
// existing durable EmailService outbox. Every run advances next_run_at and
// records a short status string for the console.

var reportScheduleEmailRE = regexp.MustCompile(`^[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}$`)

// NormalizeReportFrequency maps user input to daily/weekly/monthly. An empty
// or unsupported value returns "" so callers can reject it.
func NormalizeReportFrequency(freq string) string {
	switch strings.ToLower(strings.TrimSpace(freq)) {
	case "daily":
		return "daily"
	case "weekly":
		return "weekly"
	case "monthly":
		return "monthly"
	}
	return ""
}

// ParseReportRecipients splits a comma/semicolon/whitespace-separated list of
// addresses and validates each one. At most 10 unique recipients are allowed.
func ParseReportRecipients(raw string) ([]string, error) {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '，' || r == '；' || r == '\n' || r == '\r' || r == '\t' || r == ' '
	})
	out := make([]string, 0, len(fields))
	seen := make(map[string]bool, len(fields))
	for _, f := range fields {
		addr := strings.ToLower(strings.TrimSpace(f))
		if addr == "" {
			continue
		}
		if !reportScheduleEmailRE.MatchString(addr) {
			return nil, fmt.Errorf("收件人邮箱格式不正确：%s", f)
		}
		if seen[addr] {
			continue
		}
		seen[addr] = true
		out = append(out, addr)
	}
	if len(out) == 0 {
		return nil, errors.New("至少填写一个收件人邮箱")
	}
	if len(out) > 10 {
		return nil, errors.New("收件人最多 10 个")
	}
	return out, nil
}

// NextReportRun computes the next scheduled send time after now: 09:00 local
// time daily, next Monday 09:00 weekly, or the 1st of next month 09:00 monthly.
func NextReportRun(freq string, now time.Time) time.Time {
	freq = NormalizeReportFrequency(freq)
	loc := now.Location()
	today9 := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, loc)
	switch freq {
	case "daily":
		if now.Before(today9) {
			return today9
		}
		return today9.AddDate(0, 0, 1)
	case "monthly":
		firstNext := time.Date(now.Year(), now.Month(), 1, 9, 0, 0, 0, loc).AddDate(0, 1, 0)
		return firstNext
	default: // weekly
		offset := (int(time.Monday) - int(now.Weekday()) + 7) % 7
		candidate := today9.AddDate(0, 0, offset)
		if !candidate.After(now) {
			candidate = candidate.AddDate(0, 0, 7)
		}
		return candidate
	}
}

func reportFrequencyLabel(freq string) string {
	switch freq {
	case "daily":
		return "日报"
	case "monthly":
		return "月报"
	default:
		return "周报"
	}
}

// BuildReportEmail renders the subject and HTML body for a schedule. It reads
// from the workspace-scoped StatsService so the e-mail can only contain data
// from the schedule's own workspace.
func BuildReportEmail(scheduleName, freq string, workspaceID uint64, stats StatsService, now time.Time) (string, string, error) {
	freq = NormalizeReportFrequency(freq)
	days := 7
	switch freq {
	case "daily":
		days = 1
	case "monthly":
		days = 30
	}
	from := now.AddDate(0, 0, -days)
	overview, err := stats.Overview()
	if err != nil {
		return "", "", err
	}
	trend, err := stats.Trend("day", &from, &now)
	if err != nil {
		return "", "", err
	}
	top, err := stats.TopN(10, &from, &now)
	if err != nil {
		return "", "", err
	}
	countries, err := stats.Countries(10)
	if err != nil {
		return "", "", err
	}
	referrers, err := stats.ReferrerTypes(10)
	if err != nil {
		return "", "", err
	}
	label := reportFrequencyLabel(freq)
	name := strings.TrimSpace(scheduleName)
	if name == "" {
		name = "统计报表"
	}
	period := from.Format("2006-01-02") + " ~ " + now.Format("2006-01-02")
	subject := fmt.Sprintf("[DWZ] %s · %s · 工作区 #%d · %s", label, name, workspaceID, now.Format("2006-01-02"))

	esc := html.EscapeString
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>` + esc(subject) + `</title></head>`)
	b.WriteString(`<body style="margin:0;padding:24px;background:#f6f7f9;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,'Helvetica Neue',Arial,sans-serif;color:#1f2328;">`)
	b.WriteString(`<div style="max-width:680px;margin:0 auto;background:#ffffff;border:1px solid #d8dee4;border-radius:8px;padding:24px;">`)
	b.WriteString(`<h1 style="font-size:20px;margin:0 0 4px;">DWZ 短网址 · ` + esc(label) + `</h1>`)
	b.WriteString(`<p style="margin:0 0 16px;color:#57606a;font-size:13px;">` + esc(name) + ` · 工作区 #` + strconv.FormatUint(workspaceID, 10) + ` · 统计区间 ` + esc(period) + `</p>`)
	// Overview cards
	b.WriteString(`<table role="presentation" cellpadding="8" cellspacing="0" style="width:100%;border-collapse:collapse;margin-bottom:16px;">`)
	b.WriteString(`<tr><td style="border:1px solid #d8dee4;border-radius:6px;"><div style="font-size:12px;color:#57606a;">短链总数</div><div style="font-size:20px;font-weight:600;">` + strconv.FormatInt(overview.TotalUrls, 10) + `</div></td>`)
	b.WriteString(`<td style="border:1px solid #d8dee4;"><div style="font-size:12px;color:#57606a;">累计点击</div><div style="font-size:20px;font-weight:600;">` + strconv.FormatInt(overview.TotalClicks, 10) + `</div></td>`)
	b.WriteString(`<td style="border:1px solid #d8dee4;"><div style="font-size:12px;color:#57606a;">今日新增</div><div style="font-size:20px;font-weight:600;">` + strconv.FormatInt(overview.TodayNew, 10) + `</div></td>`)
	b.WriteString(`<td style="border:1px solid #d8dee4;"><div style="font-size:12px;color:#57606a;">今日点击</div><div style="font-size:20px;font-weight:600;">` + strconv.FormatInt(overview.TodayClicks, 10) + `</div></td></tr></table>`)

	writeTable := func(title string, headers []string, rows [][]string) {
		b.WriteString(`<h2 style="font-size:15px;margin:20px 0 8px;">` + esc(title) + `</h2>`)
		b.WriteString(`<table cellpadding="6" cellspacing="0" style="width:100%;border-collapse:collapse;font-size:13px;">`)
		b.WriteString(`<tr>`)
		for _, h := range headers {
			b.WriteString(`<th style="text-align:left;border-bottom:1px solid #d8dee4;color:#57606a;font-weight:500;">` + esc(h) + `</th>`)
		}
		b.WriteString(`</tr>`)
		if len(rows) == 0 {
			b.WriteString(`<tr><td colspan="` + strconv.Itoa(len(headers)) + `" style="color:#57606a;border-bottom:1px solid #eaeef2;">暂无数据</td></tr>`)
		}
		for _, r := range rows {
			b.WriteString(`<tr>`)
			for i, cell := range r {
				style := "border-bottom:1px solid #eaeef2;word-break:break-all;"
				if i > 0 {
					style += "white-space:nowrap;"
				}
				b.WriteString(`<td style="` + style + `">` + esc(cell) + `</td>`)
			}
			b.WriteString(`</tr>`)
		}
		b.WriteString(`</table>`)
	}

	trendRows := make([][]string, 0, len(trend))
	for _, p := range trend {
		trendRows = append(trendRows, []string{p.Label, strconv.FormatInt(p.Clicks, 10), strconv.FormatInt(p.NewURLs, 10)})
	}
	writeTable("点击趋势（按天）", []string{"日期", "点击", "新增短链"}, trendRows)

	topRows := make([][]string, 0, len(top))
	for i, u := range top {
		title := u.Title
		if title == "" {
			title = u.ShortURL
		}
		topRows = append(topRows, []string{strconv.Itoa(i + 1), u.UID, title, strconv.FormatUint(uint64(u.Clicks), 10)})
	}
	writeTable("点击 Top 10", []string{"#", "短码", "标题", "点击"}, topRows)

	countryRows := make([][]string, 0, len(countries))
	for _, c := range countries {
		countryRows = append(countryRows, []string{c.Label, strconv.FormatInt(c.Clicks, 10)})
	}
	writeTable("国家/地区分布", []string{"国家/地区", "点击"}, countryRows)

	refRows := make([][]string, 0, len(referrers))
	for _, r := range referrers {
		refRows = append(refRows, []string{r.Label, strconv.FormatInt(r.Clicks, 10)})
	}
	writeTable("来源类型分布", []string{"来源类型", "点击"}, refRows)

	b.WriteString(`<p style="margin:20px 0 0;color:#8c959f;font-size:12px;">本邮件由 DWZ 短网址定时报表自动发送，可在管理台「统计分析 → 定时报表」中停用或删除该计划。</p>`)
	b.WriteString(`</div></body></html>`)
	return subject, b.String(), nil
}

// RunReportSchedule executes one schedule now and persists its run outcome.
// It never panics on SMTP absence: when mail is not configured the schedule is
// still advanced and last_status explains why nothing was sent, preventing a
// retry storm every cron tick.
func RunReportSchedule(db *gorm.DB, email *EmailService, sched *model.ReportSchedule, now time.Time) string {
	next := NextReportRun(sched.Frequency, now)
	status := ""
	fail := func(msg string) string {
		status = msg
		if len([]rune(status)) > 240 {
			status = string([]rune(status)[:240])
		}
		_ = db.Model(&model.ReportSchedule{}).Where("id = ?", sched.ID).Updates(map[string]interface{}{
			"last_run_at": now, "last_status": status, "next_run_at": next,
		}).Error
		sched.LastRunAt = &now
		sched.LastStatus = status
		sched.NextRunAt = next
		return status
	}
	recipients, err := ParseReportRecipients(sched.Recipients)
	if err != nil {
		return fail("收件人配置无效：" + err.Error())
	}
	if email == nil || !email.Enabled() {
		return fail("邮件服务未启用（SMTP 未配置），未发送")
	}
	stats := NewStatsService(repository.NewShortUrlRepo(db), db).WithWorkspace(sched.WorkspaceID)
	subject, body, err := BuildReportEmail(sched.Name, sched.Frequency, sched.WorkspaceID, stats, now)
	if err != nil {
		return fail("生成报表失败：" + err.Error())
	}
	sent := 0
	var firstErr error
	for _, to := range recipients {
		if err := email.EnqueueKind("report", to, subject, body); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		sent++
	}
	if sent == 0 {
		msg := "邮件入队失败"
		if firstErr != nil {
			msg += "：" + firstErr.Error()
		}
		return fail(msg)
	}
	msg := fmt.Sprintf("已排队发送 %d/%d 封", sent, len(recipients))
	if firstErr != nil {
		msg += "（部分失败：" + firstErr.Error() + "）"
	}
	status = msg
	if len([]rune(status)) > 240 {
		status = string([]rune(status)[:240])
	}
	_ = db.Model(&model.ReportSchedule{}).Where("id = ?", sched.ID).Updates(map[string]interface{}{
		"last_run_at": now, "last_status": status, "next_run_at": next,
	}).Error
	sched.LastRunAt = &now
	sched.LastStatus = status
	sched.NextRunAt = next
	return status
}
