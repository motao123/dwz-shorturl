#!/usr/bin/env node
/**
 * Lighthouse 质量门禁（P3-4）
 *
 * 对**构建后的前端静态产物**（frontend/dist）跑 Lighthouse，用本地静态服务
 * （源码里的 scripts/static-server.mjs，不依赖外网），断言
 * accessibility / best-practices 两类分数不低于阈值，并把 performance / seo
 * 记为「观察项」—— 它们的分数在本机与 CI 之间抖动明显，卡死会变成随机红灯。
 *
 * 用法：
 *   cd tests/lighthouse && npm ci
 *   node tests/lighthouse/quality-gate.mjs                # 默认检查 /admin/login 与 /admin/dashboard
 *   LIGHTHOUSE_URLS="http://127.0.0.1:8899/admin/login" node tests/lighthouse/quality-gate.mjs
 *   node tests/lighthouse/quality-gate.mjs --json /tmp/lh-report.json
 *
 * 环境变量：
 *   CHROME_PATH      指定 Chromium 可执行文件（CI 用 PLAYWRIGHT 预装的或系统 chrome）
 *   LH_MIN_ACCESSIBILITY / LH_MIN_BEST_PRACTICES / LH_MIN_PERFORMANCE / LH_MIN_SEO  覆盖阈值
 *   LH_REPORT_DIR    把每个 URL 的完整 JSON 报告落盘（默认不写，避免污染工作区）
 *   LH_SKIP=1        跳过检查（只在明确说明原因时使用；CI 不设置）
 *
 * 退出码：0 通过；1 有门禁不达标；2 环境缺依赖（缺 node_modules / 缺 Chrome）。
 */

import { spawn } from 'node:child_process'
import { mkdirSync, readFileSync, readdirSync, existsSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const HERE = dirname(fileURLToPath(import.meta.url))
const REPO = resolve(HERE, '..', '..')

/** 门禁阈值。accessibility / best-practices 是硬门禁（稳定且与 P3-3/P3-4 直接相关）。 */
const MIN = {
  accessibility: num('LH_MIN_ACCESSIBILITY', 95),
  'best-practices': num('LH_MIN_BEST_PRACTICES', 93),
  performance: num('LH_MIN_PERFORMANCE', 70), // 静态站点，仅防"断崖式"劣化，不卡 90+
  seo: num('LH_MIN_SEO', 80)                  // robots.txt 在子目录静态服务下不可达，见 README 说明
}

/** 被检查的页面：管理台与会员端的「登录后第一屏」与入口。 */
const TARGETS = [
  { path: '/admin/login', label: '管理台登录页' },
  { path: '/admin/dashboard', label: '管理台仪表盘' },
  { path: '/member/login', label: '会员端登录页' }
]

/**
 * 起 lighthouse 子进程（异步）。
 *
 * 注意：**不能用 spawnSync** —— 静态服务就跑在本进程的事件循环里，
 * 同步等子进程会把事件循环整段卡住，lighthouse 抓第一个页面就 502/超时，
 * 表现出来是「整个门禁卡到 10 分钟被平台强杀」而不是一条清晰报错。
 */
function runLighthouse(args, env) {
  return new Promise((resolve) => {
    const proc = spawn(lhBin, args, { cwd: HERE, env, stdio: ['ignore', 'pipe', 'pipe'] })
    let stderr = ''
    proc.stderr.on('data', (d) => {
      stderr += d.toString()
    })
    const timer = setTimeout(() => {
      proc.kill('SIGKILL')
      stderr += '\n[ lighthouse-gate ] lighthouse 超时（300s）后被终止'
    }, 300000)
    proc.on('close', (status) => {
      clearTimeout(timer)
      resolve({ status, stderr })
    })
    proc.on('error', (err) => {
      clearTimeout(timer)
      resolve({ status: 127, stderr: String(err) })
    })
  })
}

function num(name, fallback) {
  const raw = process.env[name]
  if (raw === undefined || raw === '') return fallback
  const v = Number(raw)
  return Number.isFinite(v) ? v : fallback
}

/**
 * 找 Chromium 可执行文件。
 *
 * 优先 CHROME_PATH / CHROME（显式指定最可靠）；都没设时按下列顺序探测：
 *   1. Playwright 预装的浏览器（`PLAYWRIGHT_BROWSERS_PATH`，CI 镜像里就是它）；
 *   2. 系统 PATH 上的 chrome / chromium / google-chrome。
 * 找不到就返回空串，由调用方以「环境缺依赖」退出（exit 2），不伪装成通过。
 */
function findChrome() {
  const explicit = process.env.CHROME_PATH || process.env.CHROME
  if (explicit) {
    // 显式指定的路径不存在时**不要静默回落到自动探测**：那会让人以为
    // 「我指定了那个浏览器」，实际跑的是另一个（比如系统里另一个版本）。
    if (!existsSync(explicit)) {
      fail(2, `CHROME_PATH 指向的浏览器不存在：${explicit}`)
    }
    return explicit
  }
  const roots = [process.env.PLAYWRIGHT_BROWSERS_PATH, '/ms-playwright', '/root/.cache/ms-playwright']
  for (const root of roots) {
    if (!root || !existsSync(root)) continue
    for (const dir of sortedDirs(root)) {
      if (!dir.startsWith('chromium-')) continue
      for (const rel of ['chrome-linux64/chrome', 'chrome-linux/chrome']) {
        const cand = join(root, dir, rel)
        if (existsSync(cand)) return cand
      }
    }
  }
  for (const cand of ['chromium', 'chromium-browser', 'google-chrome', 'google-chrome-stable']) {
    const found = spawnWhich(cand)
    if (found) return found
  }
  return ''
}

function sortedDirs(root) {
  try {
    return readdirSync(root, { withFileTypes: true })
      .filter((d) => d.isDirectory())
      .map((d) => d.name)
      .sort()
      .reverse()
  } catch {
    return []
  }
}

function spawnWhich(name) {
  const dirs = (process.env.PATH || '').split(':').filter(Boolean)
  for (const d of dirs) {
    const cand = join(d, name)
    if (existsSync(cand)) return cand
  }
  return ''
}

function fail(code, msg) {
  console.error(`\n[ lighthouse-gate ] ${msg}`)
  process.exit(code)
}

if (process.env.LH_SKIP === '1') {
  console.log('[ lighthouse-gate ] LH_SKIP=1，跳过 Lighthouse 检查')
  process.exit(0)
}

// ---------- 依赖预检：缺什么说什么，不要伪装成「门禁通过」 ----------
const lhBin = join(HERE, 'node_modules', '.bin', 'lighthouse')
if (!existsSync(lhBin)) {
  fail(2, `未安装 lighthouse：${lhBin} 不存在。先运行：cd tests/lighthouse && npm ci`)
}

const chromePath = findChrome()
if (!chromePath) {
  fail(2, '找不到 Chromium：设 CHROME_PATH 指向它，或安装 npx playwright install chromium')
}

const distDir = join(REPO, 'frontend', 'dist')
if (!existsSync(join(distDir, 'index.html'))) {
  fail(2, `前端构建产物不存在：${distDir}/index.html（先运行 cd frontend && npm run build）`)
}

const { startStaticServer } = await import('./static-server.mjs')
const server = await startStaticServer({
  root: distDir,
  extraFiles: {
    '/robots.txt': join(REPO, 'robots.txt'),
    '/site.webmanifest': join(REPO, 'site.webmanifest')
  }
})

const targetUrls = process.env.LIGHTHOUSE_URLS
  ? process.env.LIGHTHOUSE_URLS.split(',').map((u) => u.trim()).filter(Boolean).map((u) => ({ url: u, label: u }))
  : TARGETS.map((t) => ({ url: `http://127.0.0.1:${server.port}${t.path}`, label: t.label }))

const reportDir = process.env.LH_REPORT_DIR || ''
if (reportDir) mkdirSync(reportDir, { recursive: true })

const results = []
let envProblem = ''

for (const target of targetUrls) {
  const outFile = join(reportDir || '/tmp', `lighthouse-${slug(target.label)}.json`)
  const args = [
    target.url,
    '--only-categories=performance,accessibility,best-practices,seo',
    '--output=json',
    `--output-path=${outFile}`,
    // 关掉「做优化建议」相关的额外抓取，缩短时间；--quiet 让 JSON 不被噪声污染
    '--quiet',
    // 静态 SPA 没有 PWA/离线诉求，也不需要 runtime 检查
    '--preset=desktop',
    `--chrome-flags=--headless=new --no-sandbox --disable-dev-shm-usage --disable-gpu ${process.env.CHROME_FLAGS || ''}`.trim()
  ]
  const env = { ...process.env, CHROME_PATH: chromePath }

  const proc = await runLighthouse(args, env)
  if (!existsSync(outFile)) {
    envProblem = `Lighthouse 未能产出报告（${target.label}）：exit=${proc.status} ${(proc.stderr || '').split('\n').slice(-6).join(' | ')}`
    console.error(`\n[ lighthouse-gate ] ${envProblem}`)
    if (/Chrome|chrome|ENOENT|not found/i.test(proc.stderr || '')) {
      console.error('  提示：Lighthouse 需要本机 Chromium。设 CHROME_PATH 指向它，或安装：npx playwright install chromium')
      process.exit(2)
    }
    results.push({ label: target.label, url: target.url, categories: {}, error: envProblem })
    continue
  }
  const json = JSON.parse(readFileSync(outFile, 'utf-8'))
  const categories = {}
  for (const [key, cat] of Object.entries(json.categories || {})) {
    categories[key] = cat.score === null ? null : Math.round(cat.score * 100)
  }
  const runtimeError = json.runtimeError?.message || ''
  results.push({ label: target.label, url: target.url, categories, runtimeError })
}

server.close()

// ---------- 断言 ----------
let failed = false
console.log('\n[ lighthouse-gate ] 结果（阈值见左括号）：')
for (const r of results) {
  const parts = ['accessibility', 'best-practices', 'performance', 'seo'].map((k) => {
    const score = r.categories?.[k]
    const min = MIN[k]
    const ok = score !== null && score !== undefined && score >= min
    if (!ok) failed = true
    return `${k}=${score ?? 'null'}(${min})${ok ? '' : ' ✗'}`
  })
  console.log(`  ${r.label} — ${parts.join('  ')}`)
  if (r.runtimeError) {
    console.log(`    runtimeError: ${r.runtimeError.slice(0, 160)}`)
    failed = true
  }
}

const summaryFile = process.env.LH_SUMMARY_FILE || ''
if (summaryFile) {
  writeFileSync(summaryFile, JSON.stringify({ thresholds: MIN, results }, null, 2) + '\n', 'utf-8')
}

if (envProblem && !results.length) fail(2, envProblem)
if (failed) fail(1, 'Lighthouse 门禁未通过（见上面标 ✗ 的项）')
console.log('[ lighthouse-gate ] 全部通过')

function slug(s) {
  return s.replace(/[^a-zA-Z0-9\u4e00-\u9fa5]+/g, '-').replace(/^-|-$/g, '').slice(0, 40) || 'page'
}
