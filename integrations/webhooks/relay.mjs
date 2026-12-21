#!/usr/bin/env node
// DWZ ShortURL Webhook relay recipe (v1.23).
//
// Receives DWZ webhook deliveries (optionally verifying X-Webhook-Signature),
// formats a human-readable line and forwards it to a chat/webhook target.
// Zero dependencies (Node.js >= 20 for global fetch).
//
//   TARGET=slack TARGET_URL=https://hooks.slack.com/services/... \
//   WEBHOOK_SECRET=<same secret as the admin webhook subscription> \
//   PORT=8787 node integrations/webhooks/relay.mjs
//
// TARGET: slack | discord | feishu | dingtalk | wecom | ntfy | stdout
//   - ntfy requires NTFY_TOPIC (e.g. NTFY_TOPIC=dwz-alerts) and TARGET_URL=https://ntfy.sh
//   - stdout only logs the formatted message (useful for local testing)
import http from 'node:http'
import crypto from 'node:crypto'
import { pathToFileURL } from 'node:url'

const EVENT_LABELS = {
  'link.created': 'link created',
  'link.updated': 'link updated',
  'link.deleted': 'link deleted',
  'link.expired': 'link expired',
  'link.health_broken': 'link destination broken',
  'link.clicked': 'link clicked',
  'member.registered': 'member registered',
  'violation.reported': 'violation reported',
  'workspace.member_changed': 'workspace members changed',
  'system.partition_alert': 'click-log partition alert',
  'system.partition_ok': 'click-log partition recovered'
}

const EVENT_ICONS = {
  'link.created': '🔗',
  'link.updated': '✏️',
  'link.deleted': '🗑️',
  'link.expired': '⏰',
  'link.health_broken': '💔',
  'link.clicked': '👆',
  'member.registered': '👤',
  'violation.reported': '🚨',
  'workspace.member_changed': '👥',
  'system.partition_alert': '⚠️',
  'system.partition_ok': '✅'
}

/** Verify the `X-Webhook-Signature` header (`sha256=<hex HMAC of raw body>`). */
export function verifySignature(secret, rawBody, signatureHeader) {
  if (!secret) return true
  if (!signatureHeader) return false
  const body = Buffer.isBuffer(rawBody) ? rawBody : Buffer.from(String(rawBody || ''))
  const expected = 'sha256=' + crypto.createHmac('sha256', secret).update(body).digest('hex')
  const got = Buffer.from(String(signatureHeader))
  const want = Buffer.from(expected)
  return got.length === want.length && crypto.timingSafeEqual(got, want)
}

/** Turn a DWZ webhook envelope into a single chat-friendly line. */
export function formatMessage(envelope) {
  const evt = envelope && typeof envelope === 'object' ? envelope : {}
  const event = String(evt.event || 'unknown')
  const data = evt.data && typeof evt.data === 'object' ? evt.data : {}
  const icon = EVENT_ICONS[event] || '🔔'
  const label = EVENT_LABELS[event] || event
  const parts = []
  if (data.short_url && data.long_url) parts.push(`${data.short_url} → ${data.long_url}`)
  else if (data.short_url) parts.push(String(data.short_url))
  else if (data.uid) parts.push(String(data.uid))
  if (data.email) parts.push(String(data.email))
  if (data.reason) parts.push(String(data.reason))
  if (data.ticket) parts.push(`ticket ${data.ticket}`)
  return `${icon} DWZ ${label}${parts.length ? ': ' + parts.join(' | ') : ''}`
}

/** Build the provider-specific JSON body for TARGET. Returns null for stdout. */
export function buildTargetPayload(target, text, envelope, topic) {
  switch (target) {
    case 'slack':
      return { text }
    case 'discord':
      return { content: text }
    case 'feishu':
      return { msg_type: 'text', content: { text } }
    case 'dingtalk':
      return { msgtype: 'text', text: { content: text } }
    case 'wecom':
      return { msgtype: 'text', text: { content: text } }
    case 'ntfy':
      return { topic: String(topic || ''), title: String((envelope && envelope.event) || 'dwz-shorturl'), message: text }
    case 'stdout':
      return null
    default:
      throw new Error(`unsupported TARGET: ${target}`)
  }
}

/** Create the HTTP request handler (exported so tests can mount it directly). */
export function createRelayHandler({ target, targetUrl, secret, topic, logger = console, send = fetch }) {
  return async (req, res) => {
    if (req.method !== 'POST') {
      res.writeHead(405, { 'content-type': 'text/plain' })
      res.end('method not allowed')
      return
    }
    let raw = ''
    for await (const chunk of req) {
      raw += chunk
      if (raw.length > 262144) {
        res.writeHead(413, { 'content-type': 'text/plain' })
        res.end('payload too large')
        return
      }
    }
    if (!verifySignature(secret, Buffer.from(raw), req.headers['x-webhook-signature'])) {
      res.writeHead(401, { 'content-type': 'text/plain' })
      res.end('invalid signature')
      return
    }
    let envelope
    try {
      envelope = JSON.parse(raw)
    } catch {
      res.writeHead(400, { 'content-type': 'text/plain' })
      res.end('invalid json')
      return
    }
    let payload
    try {
      payload = buildTargetPayload(target, formatMessage(envelope), envelope, topic)
    } catch (err) {
      res.writeHead(500, { 'content-type': 'text/plain' })
      res.end(String(err.message || err))
      return
    }
    // Acknowledge before forwarding so the DWZ delivery worker never blocks on
    // a slow chat provider; delivery state lives in DWZ's own webhook queue.
    res.writeHead(200, { 'content-type': 'application/json' })
    res.end(JSON.stringify({ ok: true }))
    if (!payload) {
      logger.log(formatMessage(envelope))
      return
    }
    try {
      const upstream = await send(targetUrl, {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify(payload)
      })
      if (upstream && !upstream.ok) logger.error(`relay: ${target} responded HTTP ${upstream.status}`)
    } catch (err) {
      logger.error(`relay: forwarding to ${target} failed: ${err.message || err}`)
    }
  }
}

function main() {
  const target = process.env.TARGET || 'stdout'
  const targetUrl = process.env.TARGET_URL || ''
  const secret = process.env.WEBHOOK_SECRET || ''
  const topic = process.env.NTFY_TOPIC || ''
  const port = Number(process.env.PORT || 8787)
  if (target !== 'stdout' && !targetUrl) {
    console.error('TARGET_URL is required unless TARGET=stdout')
    process.exit(2)
  }
  const server = http.createServer(createRelayHandler({ target, targetUrl, secret, topic }))
  server.listen(port, () => {
    console.log(`dwz webhook relay listening on :${port} (target=${target}, signature=${secret ? 'on' : 'off'})`)
    console.log(`subscribe DWZ webhooks to http://<this-host>:${port}/webhook`)
  })
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main()
}
