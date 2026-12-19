import test from 'node:test'
import assert from 'node:assert/strict'
import http from 'node:http'
import { DwzApiError, DwzShortUrlClient } from '../../sdk/dwz-shorturl.mjs'

async function withServer(handler, fn) {
  const server = http.createServer(handler)
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
  const { port } = server.address()
  try {
    await fn(`http://127.0.0.1:${port}`)
  } finally {
    await new Promise((resolve) => server.close(resolve))
  }
}

function readBody(req) {
  return new Promise((resolve) => {
    let raw = ''
    req.on('data', (c) => (raw += c))
    req.on('end', () => resolve(raw))
  })
}

test('SDK 使用 /public/api/v1 路径并携带 X-API-Key', async () => {
  const calls = []
  await withServer(
    async (req, res) => {
      const raw = await readBody(req)
      calls.push({ method: req.method, url: req.url, key: req.headers['x-api-key'], body: raw })
      let data = null
      if (req.url === '/public/api/v1/short-urls' && req.method === 'POST') {
        data = { uid: 'abc123', short_url: 'https://s.test/abc123', long_url: 'https://example.com/a', expire_at: null, created_at: '2026-12-19T00:00:00Z' }
      } else if (req.url.startsWith('/public/api/v1/short-urls?')) {
        data = { list: [{ id: 1, uid: 'abc123', long_url: 'https://example.com/a' }], total: 1, page: 1, per_page: 20 }
      } else if (req.method === 'DELETE') {
        data = null
      } else if (req.url.endsWith('/renew')) {
        data = { uid: 'abc123', short_url: 'https://s.test/abc123', expire_at: '2027-01-18T00:00:00Z' }
      } else {
        data = { id: 1, uid: 'abc123', long_url: 'https://example.com/a' }
      }
      res.writeHead(200, { 'Content-Type': 'application/json' })
      res.end(JSON.stringify({ code: 0, msg: 'success', data }))
    },
    async (baseUrl) => {
      const client = new DwzShortUrlClient({ baseUrl, apiKey: 'dwz_test_key' })

      const created = await client.createShortUrl('https://example.com/a', { custom: 'abc123', expire_days: 30 })
      assert.equal(created.uid, 'abc123')
      const first = calls[0]
      assert.equal(first.method, 'POST')
      assert.equal(first.url, '/public/api/v1/short-urls')
      assert.equal(first.key, 'dwz_test_key')
      assert.deepEqual(JSON.parse(first.body), { url: 'https://example.com/a', custom: 'abc123', expire_days: 30 })

      await client.batchCreateShortUrls(['https://a.test', 'https://b.test'], { domain_id: 1 })
      assert.deepEqual(JSON.parse(calls[1].body), { urls: ['https://a.test', 'https://b.test'], domain_id: 1 })
      assert.equal(calls[1].url, '/public/api/v1/short-urls/batch')

      const page = await client.listShortUrls({ page: 1, per_page: 20, empty: '' })
      assert.equal(calls[2].url, '/public/api/v1/short-urls?page=1&per_page=20')
      assert.equal(page.total, 1)

      await client.getShortUrl('abc123')
      assert.equal(calls[3].method, 'GET')
      assert.equal(calls[3].url, '/public/api/v1/short-urls/abc123')

      const renewed = await client.renewShortUrl('abc123', 30)
      assert.equal(calls[4].method, 'POST')
      assert.equal(calls[4].url, '/public/api/v1/short-urls/abc123/renew')
      assert.deepEqual(JSON.parse(calls[4].body), { expire_days: 30 })
      assert.ok(renewed.expire_at)

      await client.deleteShortUrl('abc123')
      assert.equal(calls[5].method, 'DELETE')
      assert.equal(calls[5].url, '/public/api/v1/short-urls/abc123')
    }
  )
})

test('SDK 将非 0 业务码映射为 DwzApiError', async () => {
  await withServer(
    (req, res) => {
      res.writeHead(401, { 'Content-Type': 'application/json' })
      res.end(JSON.stringify({ code: 40100, msg: 'invalid api key', data: { reason: 'revoked' } }))
    },
    async (baseUrl) => {
      const client = new DwzShortUrlClient({ baseUrl, apiKey: 'dwz_bad' })
      await assert.rejects(
        () => client.getShortUrl('x'),
        (err) => err instanceof DwzApiError && err.code === 40100 && err.status === 401 && err.data.reason === 'revoked' && /invalid api key/.test(err.message)
      )
    }
  )
})

test('SDK 处理非 JSON 错误响应与参数校验', async () => {
  await withServer(
    (req, res) => {
      res.writeHead(503, { 'Content-Type': 'text/plain' })
      res.end('upstream down')
    },
    async (baseUrl) => {
      const client = new DwzShortUrlClient({ baseUrl, apiKey: 'dwz_test_key' })
      await assert.rejects(
        () => client.createShortUrl('https://example.com'),
        (err) => err instanceof DwzApiError && err.status === 503 && err.code === undefined
      )
    }
  )
  assert.throws(() => new DwzShortUrlClient({ baseUrl: 'http://x' }), /apiKey is required/)
  const calls = []
  const inject = new DwzShortUrlClient({
    baseUrl: 'https://s.test/',
    apiKey: 'dwz_x',
    fetch: async (url, init) => {
      calls.push({ url, init })
      return { ok: true, status: 200, json: async () => ({ code: 0, msg: 'success', data: { uid: 'u1' } }) }
    }
  })
  const out = await inject.createShortUrl('https://example.com', {})
  assert.equal(out.uid, 'u1')
  assert.equal(calls[0].url, 'https://s.test/public/api/v1/short-urls')
  assert.equal(calls[0].init.headers['X-API-Key'], 'dwz_x')
})
