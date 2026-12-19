package service

import (
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"

	"gorm.io/gorm"
)

// TodoItem is one actionable row on the admin dashboard workbench.
type TodoItem struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Count       int64  `json:"count"`
	Severity    string `json:"severity"` // bad | warn | ok
	Link        string `json:"link"`
}

// TodoSummary aggregates everything that needs an operator's attention.
type TodoSummary struct {
	Items       []TodoItem `json:"items"`
	Total       int64      `json:"total"`
	GeneratedAt time.Time  `json:"generated_at"`
}

// TodoService builds the admin dashboard workbench.
type TodoService interface {
	Summary() (*TodoSummary, error)
}

type todoService struct {
	db            *gorm.DB
	violationRepo repository.ViolationRepo
	domainRepo    repository.DomainRepo
	memberRepo    repository.MemberRepo
}

func NewTodoService(db *gorm.DB, violationRepo repository.ViolationRepo, domainRepo repository.DomainRepo, memberRepo repository.MemberRepo) TodoService {
	return &todoService{db: db, violationRepo: violationRepo, domainRepo: domainRepo, memberRepo: memberRepo}
}

func (s *todoService) Summary() (*TodoSummary, error) {
	now := time.Now()
	out := &TodoSummary{GeneratedAt: now}
	items := make([]TodoItem, 0, 8)

	// 1. Violations awaiting review.
	unreviewed := int8(0)
	var pendingViolations int64
	if s.violationRepo != nil {
		if _, total, err := s.violationRepo.List(1, 1, &unreviewed, ""); err == nil {
			pendingViolations = total
		}
	}
	items = append(items, TodoItem{
		Key:         "violations",
		Label:       "违规审核",
		Description: "条链接等待人工复核",
		Count:       pendingViolations,
		Severity:    severity(pendingViolations > 0, "bad"),
		Link:        "/violations",
	})

	// 2. Domains whose TLS certificate is expired or expiring within 30 days.
	var sslExpired, sslExpiring int64
	if s.domainRepo != nil {
		if domains, err := s.domainRepo.List(nil); err == nil {
			deadline := now.Add(30 * 24 * time.Hour)
			for _, d := range domains {
				if d.Status != 1 || d.SSLExpireAt == nil {
					continue
				}
				if d.SSLExpireAt.Before(now) {
					sslExpired++
				} else if d.SSLExpireAt.Before(deadline) {
					sslExpiring++
				}
			}
		}
	}
	sslCount := sslExpired + sslExpiring
	sslSeverity := "ok"
	if sslExpired > 0 {
		sslSeverity = "bad"
	} else if sslExpiring > 0 {
		sslSeverity = "warn"
	}
	items = append(items, TodoItem{
		Key:         "domain_ssl",
		Label:       "域名证书",
		Description: "个域名证书已过期或 30 天内到期",
		Count:       sslCount,
		Severity:    sslSeverity,
		Link:        "/domains",
	})

	// 3. Webhook deliveries that failed in the last 24 hours.
	var failedWebhooks int64
	if s.db != nil {
		_ = s.db.Model(&model.WebhookDelivery{}).
			Where("success = 0 AND created_at >= ?", now.Add(-24*time.Hour)).
			Count(&failedWebhooks).Error
	}
	items = append(items, TodoItem{
		Key:         "webhooks",
		Label:       "Webhook 投递失败",
		Description: "条投递在近 24 小时内失败",
		Count:       failedWebhooks,
		Severity:    severity(failedWebhooks > 0, "warn"),
		Link:        "/webhooks",
	})

	// 3b. Durable webhook jobs that exhausted retries in the last 24 hours.
	var failedWebhookJobs int64
	if s.db != nil {
		_ = s.db.Model(&model.WebhookJob{}).
			Where("status = ? AND finished_at >= ?", "failed", now.Add(-24*time.Hour)).
			Count(&failedWebhookJobs).Error
	}
	items = append(items, TodoItem{
		Key:         "webhook_jobs",
		Label:       "Webhook 投递队列失败",
		Description: "个 Webhook 投递任务重试耗尽，可在「Webhook 推送 → 投递队列」手动重试",
		Count:       failedWebhookJobs,
		Severity:    severity(failedWebhookJobs > 0, "warn"),
		Link:        "/webhooks?tab=jobs",
	})

	// 4. Unverified members.
	var unverified int64
	if s.memberRepo != nil {
		unverified, _ = s.memberRepo.CountUnverified()
	}
	items = append(items, TodoItem{
		Key:         "members",
		Label:       "待验证会员",
		Description: "位注册用户尚未验证邮箱",
		Count:       unverified,
		Severity:    severity(unverified > 0, "warn"),
		Link:        "/members",
	})

	// 5. Expired links that are still marked active (needs cleanup / renewal).
	var staleExpired int64
	if s.db != nil {
		_ = s.db.Model(&model.ShortUrl{}).
			Where("deleted_at IS NULL AND status = 1 AND expire_at IS NOT NULL AND expire_at < ?", now).
			Count(&staleExpired).Error
	}
	items = append(items, TodoItem{
		Key:         "expired_links",
		Label:       "已过期短链",
		Description: "条短链已过有效期，可清理或续期",
		Count:       staleExpired,
		Severity:    severity(staleExpired > 0, "warn"),
		Link:        "/short-urls",
	})

	// 6. Active links whose destination failed the health check (P1-5).
	var brokenLinks int64
	if s.db != nil {
		_ = s.db.Model(&model.ShortUrl{}).
			Where("deleted_at IS NULL AND status = 1 AND (expire_at IS NULL OR expire_at > ?) AND health_status = ?",
				now, "broken").
			Count(&brokenLinks).Error
	}
	items = append(items, TodoItem{
		Key:         "link_health",
		Label:       "失效短链",
		Description: "条启用中的短链目标地址巡检异常（已连续失败），请复核后决定停用或修复",
		Count:       brokenLinks,
		Severity:    severity(brokenLinks > 0, "warn"),
		Link:        "/short-urls?health=broken",
	})

	// 7. Emails that exhausted retries in the last 24 hours (durable outbox).
	var failedMail int64
	if s.db != nil {
		_ = s.db.Model(&model.EmailDelivery{}).
			Where("status = 'failed' AND updated_at >= ?", now.Add(-24*time.Hour)).
			Count(&failedMail).Error
	}
	items = append(items, TodoItem{
		Key:         "mail_failed",
		Label:       "邮件投递失败",
		Description: "封邮件近 24 小时重试耗尽，请检查「系统监控 → 邮件投递」与 SMTP 配置",
		Count:       failedMail,
		Severity:    severity(failedMail > 0, "warn"),
		Link:        "/monitor",
	})

	for i := range items {
		if items[i].Severity == "ok" && items[i].Count > 0 {
			items[i].Severity = "warn"
		}
		out.Total += items[i].Count
	}
	out.Items = items
	return out, nil
}

func severity(hasIssue bool, level string) string {
	if hasIssue {
		return level
	}
	return "ok"
}
