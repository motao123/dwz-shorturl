import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import http from 'node:http'
import crypto from 'node:crypto'
import { verifySignature, formatMessage, buildTargetPayload, createRelayHandler } from '../../integrations/webhooks/relay.mjs'

function sign(secret, raw) {
  return 'sha256=' + crypto.createHmac('sha256', secret).update(raw).digest('hex')
}

function post(port, raw, headers = {}) {
  return new Promise((resolve, reject) => {
    const req = http.request({ host: '127.0.0.1', port, path: '/webhook', method: 'POST', headers: { 'content-type': 'application/json', ...headers } }, (res) => {
      let body = ''
      res.on('data', (c) => (body += c))
      res.on('end', () => resolve({ status: res.statusCode, body }))
    })
    req.on('error', reject)
    req.end(raw)
  })
}

function get(port) {
  return new Promise((resolve, reject) => {
    http.get({ host: '127.0.0.1', port, path: '/webhook' }, (res) => {
      res.resume()
      res.on('end', () => resolve(res.statusCode))
    }).on('error', reject)
  })
}

describe('webhook relay recipe', () => {
  it('verifies X-Webhook-Signature and rejects tampering', () => {
    const raw = '{"id":"e1","event":"link.created"}'
    assert.equal(verifySignature('', raw, undefined), true)
    assert.equal(verifySignature('s3cret', raw, undefined), false)
    assert.equal(verifySignature('s3cret', raw, sign('s3cret', raw)), true)
    assert.equal(verifySignature('s3cret', raw + ' ', sign('s3cret', raw)), false)
    assert.equal(verifySignature('other', raw, sign('s3cret', raw)), false)
  })

  it('formats every known event and falls back for unknown ones', () => {
    const created = formatMessage({ event: 'link.created', data: { short_url: 'https://s.example.com/abc123', long_url: 'https://example.com/a' } })
    assert.match(created, /link created/)
    assert.match(created, /https:\/\/s\.example\.com\/abc123 → https:\/\/example\.com\/a/)
    assert.match(formatMessage({ event: 'link.clicked', data: { short_url: 'https://s.example.com/abc123' } }), /link clicked/)
    assert.match(formatMessage({ event: 'violation.reported', data: { uid: 'abc123', reason: 'phishing', ticket: 'K7Q2M4XZ6B3N5V7A' } }), /violation reported.*phishing.*ticket K7Q2M4XZ6B3N5V7A/)
    assert.match(formatMessage({ event: 'member.registered', data: { email: 'u@example.com' } }), /member registered.*u@example\.com/)
    assert.match(formatMessage({ event: 'custom.event', data: {} }), /custom\.event/)
  })

  it('builds provider-specific payloads', () => {
    const env = { event: 'link.created' }
    assert.deepEqual(buildTargetPayload('slack', 'hi', env), { text: 'hi' })
    assert.deepEqual(buildTargetPayload('discord', 'hi', env), { content: 'hi' })
    assert.deepEqual(buildTargetPayload('feishu', 'hi', env), { msg_type: 'text', content: { text: 'hi' } })
    assert.deepEqual(buildTargetPayload('dingtalk', 'hi', env), { msgtype: 'text', text: { content: 'hi' } })
    assert.deepEqual(buildTargetPayload('wecom', 'hi', env), { msgtype: 'text', text: { content: 'hi' } })
    assert.deepEqual(buildTargetPayload('ntfy', 'hi', env, 'alerts'), { topic: 'alerts', title: 'link.created', message: 'hi' })
    assert.equal(buildTargetPayload('stdout', 'hi', env), null)
    assert.throws(() => buildTargetPayload('fax', 'hi', env), /unsupported TARGET/)
  })

  it('receives signed webhooks, forwards to the target and rejects bad requests', async () => {
    const logs = []
    const sent = []
    const handler = createRelayHandler({
      target: 'slack',
      targetUrl: 'https://hooks.example.test/services/T/B/X',
      secret: 'topsecret',
      logger: { log: (m) => logs.push(m), error: (m) => logs.push('ERR ' + m) },
      send: async (url, init) => {
        sent.push({ url, payload: JSON.parse(init.body) })
        return { ok: true, status: 200 }
      }
    })
    const server = http.createServer(handler)
    await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
    const port = server.address().port
    try {
      const raw = JSON.stringify({ id: 'evt-1', event: 'link.created', timestamp: 1700000000, data: { short_url: 'https://s.example.com/abc123', long_url: 'https://example.com/a' } })
      assert.equal(await get(port), 405)
      assert.equal((await post(port, raw, { 'X-Webhook-Signature': 'sha256=deadbeef' })).status, 401)
      assert.equal((await post(port, raw)).status, 401)
      const ok = await post(port, raw, { 'X-Webhook-Signature': sign('topsecret', raw) })
      assert.equal(ok.status, 200)
      assert.equal(JSON.parse(ok.body).ok, true)
      // Give the async forward a tick to run.
      await new Promise((r) => setTimeout(r, 20))
      assert.equal(sent.length, 1)
      assert.equal(sent[0].url, 'https://hooks.example.test/services/T/B/X')
      assert.match(sent[0].payload.text, /link created: https:\/\/s\.example\.com\/abc123 → https:\/\/example\.com\/a/)
      assert.equal(logs.length, 0)
    } finally {
      await new Promise((resolve) => server.close(resolve))
    }
  })
})
