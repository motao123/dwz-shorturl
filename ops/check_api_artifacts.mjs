#!/usr/bin/env node
// CI 门禁：OpenAPI 驱动产物必须与 openapi.json 完全一致（P1-7）。
import { existsSync, readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { buildArtifacts } from './gen_api_artifacts.mjs'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const spec = JSON.parse(readFileSync(resolve(root, 'openapi.json'), 'utf8'))
const files = buildArtifacts(spec)

const stale = []
for (const f of files) {
  const full = resolve(root, f.path)
  const actual = existsSync(full) ? readFileSync(full, 'utf8') : null
  // Normalize CRLF so Windows checkouts compare equal to generated LF content.
  const normalized = actual === null ? null : actual.replace(/\r\n/g, '\n')
  if (normalized !== f.content.replace(/\r\n/g, '\n')) stale.push(f.path)
}
if (stale.length) {
  console.error('以下 OpenAPI 生成产物与 openapi.json 不一致：')
  for (const p of stale) console.error('  - ' + p)
  console.error('请运行：node ops/gen_api_artifacts.mjs')
  process.exit(1)
}

// Contract checks: the v1 public API must be present and legacy aliases marked deprecated.
const problems = []
for (const p of ['/public/api/v1/short-urls', '/public/api/v1/short-urls/{uid}', '/public/api/v1/short-urls/batch', '/public/api/v1/short-urls/{uid}/renew']) {
  if (!spec.paths[p]) problems.push(`缺少版本化公开接口 ${p}`)
}
for (const [p, item] of Object.entries(spec.paths)) {
  if (!p.startsWith('/public/api/') || p.startsWith('/public/api/v1/') || p === '/public/api/report-status') continue
  for (const [m, op] of Object.entries(item)) {
    if (op && Object.keys(op).length && op.deprecated !== true) {
      problems.push(`旧版公开接口 ${m.toUpperCase()} ${p} 未标记 deprecated`)
    }
  }
}
for (const p of ['/admin/api/search', '/admin/api/notifications', '/admin/api/monitor/link-health']) {
  if (!spec.paths[p]) problems.push(`缺少新增管理接口 ${p}`)
}
if (problems.length) {
  console.error('OpenAPI 契约检查失败：\n  - ' + problems.join('\n  - '))
  process.exit(1)
}

const opCount = files[0].content.split('\n').filter((l) => l.startsWith('  { method: ')).length
console.log(`API 生成产物一致（${files.length} 个文件，${Object.keys(spec.paths).length} 条路径，${opCount} 个操作）`)
