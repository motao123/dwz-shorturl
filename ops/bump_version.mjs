#!/usr/bin/env node
// 单一入口升级版本号：node ops/bump_version.mjs 1.4.0
//
// 同步位置（只改真正的版本号字段，绝不做全局字符串替换误伤 lockfile 依赖版本）：
//   - frontend/package.json
//   - frontend/package-lock.json（仅顶层 version 与 packages[""].version）
//   - README.md 中的发布标签示例 vX.Y.Z
//   - tests/ui/browser_regression.py 中的版本断言
//   - openapi.json（由 backend/cmd/openapi 重新生成）
//   - CHANGELOG.md 顶部插入新版本小节骨架（已存在则跳过）
import { execFileSync } from 'node:child_process'
import { readFileSync, writeFileSync, existsSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const next = (process.argv[2] || '').trim().replace(/^v/, '')
if (!/^\d+\.\d+\.\d+$/.test(next)) {
  console.error('用法：node ops/bump_version.mjs <X.Y.Z>（例如 1.4.0）')
  process.exit(2)
}

const pkgPath = resolve(root, 'frontend/package.json')
const lockPath = resolve(root, 'frontend/package-lock.json')
const pkg = JSON.parse(readFileSync(pkgPath, 'utf8'))
const old = pkg.version
if (old === next) {
  console.error(`当前版本已是 ${next}，无需升级`)
  process.exit(1)
}
pkg.version = next
writeFileSync(pkgPath, JSON.stringify(pkg, null, 2) + '\n')

const lock = JSON.parse(readFileSync(lockPath, 'utf8'))
lock.version = next
if (!lock.packages || !lock.packages['']) {
  console.error('package-lock.json 缺少 packages[""] 根条目')
  process.exit(1)
}
lock.packages[''].version = next
writeFileSync(lockPath, JSON.stringify(lock, null, 2) + '\n')

function replaceVersionRefs(relPath, required = true) {
  const file = resolve(root, relPath)
  if (!existsSync(file)) {
    if (required) throw new Error(`缺少文件 ${relPath}`)
    return 0
  }
  const src = readFileSync(file, 'utf8')
  const re = new RegExp(`v${old.replace(/\./g, '\\.')}(?![0-9A-Za-z.-])`, 'g')
  const count = (src.match(re) || []).length
  if (required && count === 0) throw new Error(`${relPath} 中没有找到旧版本 v${old}`)
  writeFileSync(file, src.replace(re, `v${next}`))
  return count
}

const readmeCount = replaceVersionRefs('README.md')
const testCount = replaceVersionRefs('tests/ui/browser_regression.py')

// README.en.md carries the same release tag example as README.md; keep it in sync when present.
replaceVersionRefs('README.en.md', false)

const changelogPath = resolve(root, 'CHANGELOG.md')
if (existsSync(changelogPath)) {
  const cl = readFileSync(changelogPath, 'utf8')
  if (!cl.includes(`## v${next} `)) {
    const firstHeading = cl.search(/^## v\d+\.\d+\.\d+/m)
    if (firstHeading < 0) {
      console.error('CHANGELOG.md 中找不到版本小节标题')
      process.exit(1)
    }
    const date = new Date().toISOString().slice(0, 10)
    const block = `## v${next} — ${date}\n\n- 待补充：本版本变更说明。\n\n`
    writeFileSync(changelogPath, cl.slice(0, firstHeading) + block + cl.slice(firstHeading))
  }
}

// 重新生成 openapi.json（版本号随 frontend/package.json 变化）
const backendDir = resolve(root, 'backend')
const generated = execFileSync('go', ['run', './cmd/openapi'], {
  cwd: backendDir,
  encoding: 'utf8',
  maxBuffer: 32 * 1024 * 1024
})
writeFileSync(resolve(root, 'openapi.json'), generated)

// Keep the Helm chart version/appVersion aligned with the release when the chart exists.
const chartPath = resolve(root, 'deploy/helm/dwz-shorturl/Chart.yaml')
if (existsSync(chartPath)) {
  let chart = readFileSync(chartPath, 'utf8')
  chart = chart.replace(new RegExp('^version:.*$', 'm'), `version: ${next}`)
  chart = chart.replace(new RegExp('^appVersion:.*$', 'm'), `appVersion: "${next}"`)
  writeFileSync(chartPath, chart)
}

console.log(`版本已升级：${old} -> ${next}`)
console.log(`已同步 README(${readmeCount}) / browser_regression(${testCount}) / package-lock 根版本 / openapi.json / CHANGELOG`)
console.log('请补充 CHANGELOG.md 的本版本说明后提交并打 annotated tag。')
