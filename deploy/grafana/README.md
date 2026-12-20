# Grafana dashboard

`dwz-shorturl-dashboard.json` is a ready-to-import Grafana dashboard for the
Prometheus metrics exposed by the Go backend at `GET /metrics`.

## Panels

- **Service health**: backend up, admin DB up, Redis up, restore-drill status, uptime, goroutines, click-queue depth
- **Click pipeline**: clicks persisted / dropped / failed / bot-ignored per minute (the `-race`-safe click queue counters)
- **Webhook delivery queue**: pending, processing, failed (24h), delivered (24h)
- **Mail outbox & backups**: outbox pending, failures (24h), last backup age, last restore-drill age, mail sent/failed/pending

## Usage

1. Make sure Prometheus scrapes the backend metrics endpoint. `deploy/prometheus/prometheus.yml`
   and `deploy/prometheus/alert-rules.yml` show the expected scrape config and alert rules.
   In Docker Compose the endpoint is proxied at `/metrics` on the web service (restrict it at the edge if
   your server is exposed to the internet).
2. In Grafana: **Dashboards → New → Import → Upload JSON file**, pick `dwz-shorturl-dashboard.json`, and
   select your Prometheus data source when prompted (the `DS_PROMETHEUS` variable).
3. Alerts: pair the dashboard with `deploy/prometheus/alert-rules.yml`
   (`DwzWebhookDeliveryFailed`, `DwzWebhookBacklog`, backup/restore/mail alerts).

Metric reference:

| Metric | Meaning |
|---|---|
| `dwz_up` / `dwz_db_up` / `dwz_public_db_up` / `dwz_redis_up` | Liveness and dependency probes (1 = healthy) |
| `dwz_click_queue_pending` / `dwz_click_queue_capacity` | In-memory click event queue depth / buffer size |
| `dwz_clicks_persisted_total` | Clicks successfully written to `click_logs` |
| `dwz_clicks_dropped_total` / `dwz_clicks_failed_total` | Clicks lost because the queue was full / DB insert failed |
| `dwz_clicks_bot_ignored_total` | Bot / preview / monitor clicks recorded with `is_bot=1` and excluded from stats |
| `dwz_webhook_jobs_pending` / `_processing` | Webhook delivery queue backlog |
| `dwz_webhook_jobs_success_24h` / `_failed_24h` | Webhook outcomes in the last 24 hours |
| `dwz_mail_outbox_pending` / `dwz_mail_sent_24h` / `dwz_mail_failed_24h` | Durable mail outbox state |
| `dwz_backup_last_success_timestamp_seconds` | Timestamp of the newest database backup |
| `dwz_restore_drill_passed` / `dwz_restore_drill_last_success_timestamp_seconds` | Last restore-drill result and freshness |
