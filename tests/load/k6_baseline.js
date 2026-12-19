// k6 压测基线（CI 由 deploy/e2e.sh 在 E2E_LOAD_TEST=1 时对隔离栈执行）。
//
// 测两条只读热路径：
//   - redirect: GET /<uid>  （Go 跳转 + Redis 热缓存，期望 302）
//   - home:     GET /       （PHP 首页，缓存 HTML 渲染，期望 200）
// setup 先用管理员登录建一条唯一短链并预热一次，避免把一次性建链成本算进基线。
//
// 环境变量：
//   BASE_URL        默认 http://frontend（compose 内网服务名）
//   ADMIN_USERNAME  默认 admin
//   ADMIN_PASSWORD  必填（由 e2e.sh 传入隔离栈随机口令）
//
// 阈值即门禁：任一阈值不满足 k6 以非 0 退出，从而让 CI 阶段变红。
import http from 'k6/http'
import { check } from 'k6'

const BASE = (__ENV.BASE_URL || 'http://frontend').replace(/\/+$/, '')
const ADMIN_USERNAME = __ENV.ADMIN_USERNAME || 'admin'
const ADMIN_PASSWORD = __ENV.ADMIN_PASSWORD || ''

export const options = {
  scenarios: {
    redirect: {
      executor: 'constant-arrival-rate',
      rate: 30,
      timeUnit: '1s',
      duration: '15s',
      preAllocatedVUs: 20,
      maxVUs: 60,
      exec: 'hitRedirect',
    },
    home: {
      executor: 'constant-arrival-rate',
      rate: 5,
      timeUnit: '1s',
      duration: '15s',
      preAllocatedVUs: 5,
      maxVUs: 20,
      exec: 'hitHome',
    },
  },
  thresholds: {
    checks: ['rate>0.99'],
    http_req_failed: ['rate<0.01'],
    'http_req_duration{scenario:redirect}': ['p(95)<400', 'p(99)<1000'],
    'http_req_duration{scenario:home}': ['p(95)<1000'],
  },
  discardResponseBodies: true,
  summaryTrendStats: ['avg', 'min', 'med', 'p(90)', 'p(95)', 'p(99)', 'max'],
}

export function setup() {
  const headers = { 'Content-Type': 'application/json' }
  const login = http.post(
    `${BASE}/admin/api/auth/login`,
    JSON.stringify({ username: ADMIN_USERNAME, password: ADMIN_PASSWORD }),
    // discardResponseBodies 只用于压测场景；setup 需要读 JSON，逐请求覆盖回 text。
    { headers, responseType: 'text', tags: { name: 'setup_login' } }
  )
  const loginData = login.json('data') || {}
  const token = loginData.access_token || ''
  if (login.status !== 200 || !token) {
    throw new Error(`admin login failed: status=${login.status} body=${String(login.body).slice(0, 200)}`)
  }

  const target = `https://example.com/k6-baseline-${Date.now()}`
  const created = http.post(
    `${BASE}/admin/api/short-urls`,
    JSON.stringify({ url: target }),
    { headers: { ...headers, Authorization: `Bearer ${token}` }, responseType: 'text', tags: { name: 'setup_create' } }
  )
  const createdData = created.json('data') || {}
  const uid = createdData.uid || ''
  if (created.status !== 200 || !uid) {
    throw new Error(`create short url failed: status=${created.status} body=${String(created.body).slice(0, 200)}`)
  }

  // 预热一次跳转，确保基线测到的是热缓存路径而非首次数据库回源。
  const warm = http.get(`${BASE}/${uid}`, { redirects: 0, tags: { name: 'setup_warm' } })
  if (warm.status !== 302) {
    throw new Error(`short url not redirecting: status=${warm.status}`)
  }
  return { uid }
}

export function hitRedirect(data) {
  const res = http.get(`${BASE}/${data.uid}`, { redirects: 0, tags: { name: 'redirect' } })
  check(res, { 'redirect status is 302': (r) => r.status === 302 })
}

export function hitHome() {
  const res = http.get(`${BASE}/`, { tags: { name: 'home' } })
  check(res, { 'home status is 200': (r) => r.status === 200 })
}

// 所有 scenario 都显式指定 exec，这里仅满足 k6 对默认导出函数的校验要求。
export default function () {}
