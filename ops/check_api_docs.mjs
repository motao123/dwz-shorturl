#!/usr/bin/env node
// api.html 与 openapi.json 契约一致性检查：
//   node ops/check_api_docs.mjs
//
// 1) api.html 中出现的「METHOD /path」必须存在于 openapi.json 且方法匹配；
// 2) openapi.json 中全部 /public/api/* 路由必须在 api.html 有文档说明。
// 防止改了路由/OpenAPI 后公共文档仍描述不存在的接口（或遗漏公开接口）。
import { readFileSync, existsSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const openapiFile = resolve(root, 'openapi.json')
const htmlFile = resolve(root, 'api.html')
if (!existsSync(openapiFile) || !existsSync(htmlFile)) {
  console.error('缺少 openapi.json 或 api.html')
  process.exit(2)
}
const doc = JSON.parse(readFileSync(openapiFile, 'utf8'))
const paths = doc.paths || {}
const html = readFileSync(htmlFile, 'utf8')

const errors = []
const normalize = (p) => p.replace(/:([A-Za-z_]+)/g, '{$1}').replace(/[.,;:）)]+$/, '')
const seen = new Set()
const re = /\b(GET|POST|PUT|PATCH|DELETE)\s+(\/(?:public|member|admin)\/api\/[A-Za-z0-9_./{}:-]+)/g
let m
while ((m = re.exec(html))) {
  const method = m[1].toLowerCase()
  const path = normalize(m[2])
  seen.add(`${method} ${path}`)
  if (!paths[path] || !paths[path][method]) {
    errors.push(`api.html 描述的方法/路径不在 OpenAPI 中：${m[1]} ${path}`)
  }
}
if (seen.size === 0) {
  errors.push('api.html 中未解析到任何 METHOD /path 描述，检查文档结构是否变化')
}

for (const [path, ops] of Object.entries(paths)) {
  if (!path.startsWith('/public/api/')) continue
  // P1-7：公开 API 规范路径为 /public/api/v1/*；旧未版本化路径在文档中由同名 v1 路径覆盖即可。
  const canonical = path.startsWith('/public/api/v1/') ? path : path.replace('/public/api/', '/public/api/v1/')
  const candidates = [path, canonical]
  if (!candidates.some((c) => html.includes(c))) {
    // 例子里的占位路径（如 mylink/renew）也算文档覆盖
    const loose = canonical.replace(/\{[^}]+\}/g, '').replace(/\/+$/, '')
    if (!html.includes(loose)) {
      errors.push(`openapi.json 公开路由缺少 api.html 文档：${path}（规范路径 ${canonical}）`)
    }
  }
}

if (errors.length) {
  console.error('API 文档一致性检查失败：')
  for (const e of errors) console.error(' - ' + e)
  process.exit(1)
}
console.log(`API 文档一致性检查通过：${seen.size} 条方法/路径引用，${Object.keys(paths).filter((p) => p.startsWith('/public/api/')).length} 条公开路由全覆盖`)
