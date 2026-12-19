#!/usr/bin/env node
// 版本一致性门禁：CI / 本地发布前校验所有版本引用同源。
//   node ops/check_version_sync.mjs
// 检查 package.json / package-lock 根版本 / openapi.json / README / 浏览器回归 / CHANGELOG 顶部小节。
import { readFileSync, existsSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const errors = []

function readJSON(rel) {
  const file = resolve(root, rel)
  if (!existsSync(file)) {
    errors.push(`${rel} 不存在`)
    return null
  }
  try {
    return JSON.parse(readFileSync(file, 'utf8'))
  } catch (e) {
    errors.push(`${rel} 不是合法 JSON: ${e.message}`)
    return null
  }
}

const pkg = readJSON('frontend/package.json')
const lock = readJSON('frontend/package-lock.json')
const openapi = readJSON('openapi.json')
if (!pkg) {
  console.error(errors.join('\n'))
  process.exit(1)
}
const version = pkg.version
if (!/^\d+\.\d+\.\d+$/.test(version || '')) {
  errors.push(`frontend/package.json version 非语义化版本：${version}`)
}
if (lock) {
  if (lock.version !== version) errors.push(`package-lock.json version=${lock.version} 与 package.json ${version} 不一致`)
  if (lock.packages?.['']?.version !== version) {
    errors.push(`package-lock.json packages[""].version=${lock.packages?.['']?.version} 与 package.json ${version} 不一致`)
  }
}
if (openapi && openapi.info?.version !== version) {
  errors.push(`openapi.json info.version=${openapi.info?.version} 与 package.json ${version} 不一致（请运行 go run ./cmd/openapi）`)
}

const tag = `v${version}`
const readmeFile = resolve(root, 'README.md')
if (!existsSync(readmeFile)) {
  errors.push('README.md 不存在')
} else {
  const text = readFileSync(readmeFile, 'utf8')
  const refs = [...new Set(text.match(/v\d+\.\d+\.\d+/g) || [])]
  const stale = refs.filter((v) => v !== tag)
  if (!refs.includes(tag)) errors.push(`README.md 缺少当前版本引用 ${tag}`)
  if (stale.length) errors.push(`README.md 含旧版本引用：${stale.join(', ')}（当前 ${tag}）`)
}

// 浏览器回归里有历史断言（如 v1.1.0 不应出现在页脚）与模拟更新版本（v1.9.0），
// 不能要求所有 vX.Y.Z 字面量都等于当前版本；只校验当前版本在 3 处活跃引用中生效。
const brFile = resolve(root, 'tests/ui/browser_regression.py')
if (!existsSync(brFile)) {
  errors.push('tests/ui/browser_regression.py 不存在')
} else {
  const text = readFileSync(brFile, 'utf8')
  const occurrences = (text.match(new RegExp(`${tag.replace(/\./g, '\\.')}(?![0-9A-Za-z.-])`, 'g')) || []).length
  if (occurrences < 3) {
    errors.push(`tests/ui/browser_regression.py 中 ${tag} 引用不足（${occurrences}/3：mock update_tag、当前版本断言、还原 update_tag）`)
  }
  if (!text.includes(`'update_tag': '${tag}'`)) {
    errors.push(`tests/ui/browser_regression.py 的 mock update_tag 未同步为 ${tag}`)
  }
}

const clFile = resolve(root, 'CHANGELOG.md')
if (!existsSync(clFile)) {
  errors.push('CHANGELOG.md 不存在')
} else {
  const cl = readFileSync(clFile, 'utf8')
  if (!new RegExp(`^## ${tag.replace(/\./g, '\\.')} — `, 'm').test(cl)) {
    errors.push(`CHANGELOG.md 缺少当前版本小节 "## ${tag} — YYYY-MM-DD"`)
  }
  const first = cl.match(/^## (v\d+\.\d+\.\d+) /m)
  if (first && first[1] !== tag) {
    errors.push(`CHANGELOG.md 顶部最新版本是 ${first[1]}，应为 ${tag}`)
  }
}

if (errors.length) {
  console.error('版本一致性检查失败：')
  for (const e of errors) console.error(' - ' + e)
  process.exit(1)
}
console.log(`版本一致性检查通过：${tag}`)
