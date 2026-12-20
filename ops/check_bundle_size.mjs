#!/usr/bin/env node
// 首屏传输体积护栏：node ops/check_bundle_size.mjs
// 解析 frontend/dist/{index,member}.html 中入口直接引用的 JS/CSS（含 modulepreload），
// 按 gzip 后字节数校验阈值，防止再次把整包 Element Plus 合并进共享 chunk。
import { readFileSync, existsSync } from 'node:fs'
import { gzipSync } from 'node:zlib'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const dist = resolve(root, 'frontend/dist')

// v1.21：管理台新增 SAML/SCIM/个人主页/转化追踪界面与 118 条英文词典条目，
// 入口首屏 gzip 由 ~159.5KB 增至 ~161KB；预算同步微调至 165KB（仍远低于
// Element Plus 整包误并入共享 chunk 时的体积，保留该护栏的告警意义）。
const BUDGET = {
  'member.html': 130 * 1024,
  'index.html': 165 * 1024,
}

let failed = false
for (const [page, budget] of Object.entries(BUDGET)) {
  const file = resolve(dist, page)
  if (!existsSync(file)) {
    console.error(`缺少构建产物：frontend/dist/${page}`)
    process.exit(2)
  }
  const html = readFileSync(file, 'utf8')
  const refs = [...new Set([...html.matchAll(/(?:src|href)="\.\/(assets\/[^"]+)"/g)].map((m) => m[1]))]
  let total = 0
  let js = 0
  for (const rel of refs) {
    const asset = resolve(dist, rel)
    if (!existsSync(asset)) continue
    const raw = readFileSync(asset)
    const gz = gzipSync(raw, { level: 6 }).length
    total += gz
    if (rel.endsWith('.js')) js += gz
  }
  const ok = total <= budget
  if (!ok) failed = true
  console.log(`${ok ? 'PASS' : 'FAIL'} ${page}: 入口首屏 gzip ${(total / 1024).toFixed(1)}KB（JS ${(js / 1024).toFixed(1)}KB），预算 ≤ ${(budget / 1024).toFixed(0)}KB`)
}
if (failed) {
  console.error('首屏体积超出预算：检查 vite.config.ts manualChunks 是否又把 element-plus 整包合并进共享 chunk')
  process.exit(1)
}
