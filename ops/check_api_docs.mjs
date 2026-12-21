#!/usr/bin/env node
// api.html / api.en.html 与 openapi.json 契约一致性检查：
//   node ops/check_api_docs.mjs
//
// 1) 两份文档中出现的「METHOD /path」必须存在于 openapi.json 且方法匹配；
// 2) openapi.json 中全部 /public/api/* 路由必须在两份文档中都有说明；
// 3) 中英文文档的端点集合必须完全一致（v1.22 起英文版为完整镜像，防止只译一半）；
// 4) 英文文档正文不得残留中文（顶栏「中文」语言切换链接除外）。
// 防止改了路由/OpenAPI 后公共文档仍描述不存在的接口（或英文版漏译/漏更新）。
import { readFileSync, existsSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const openapiFile = resolve(root, 'openapi.json')
const docs = [
  { file: 'api.html', label: 'api.html', lang: 'zh' },
  { file: 'api.en.html', label: 'api.en.html', lang: 'en' }
]
for (const f of [...docs.map((d) => d.file), 'openapi.json']) {
  if (!existsSync(resolve(root, f))) {
    console.error('缺少 ' + f)
    process.exit(2)
  }
}
const doc = JSON.parse(readFileSync(openapiFile, 'utf8'))
const paths = doc.paths || {}

const errors = []
const normalize = (p) => p.replace(/:([A-Za-z_]+)/g, '{$1}').replace(/[.,;:）)]+$/, '')
const re = /\b(GET|POST|PUT|PATCH|DELETE)\s+(\/(?:public|member|admin)\/api\/[A-Za-z0-9_./{}:-]+)/g
const seenByDoc = new Map()

for (const d of docs) {
  const html = readFileSync(resolve(root, d.file), 'utf8')
  const seen = new Set()
  let m
  while ((m = re.exec(html))) {
    const method = m[1].toLowerCase()
    const path = normalize(m[2])
    seen.add(`${method} ${path}`)
    if (!paths[path] || !paths[path][method]) {
      errors.push(`${d.label} 描述的方法/路径不在 OpenAPI 中：${m[1]} ${path}`)
    }
  }
  seenByDoc.set(d.file, seen)
  if (seen.size === 0) {
    errors.push(`${d.label} 中未解析到任何 METHOD /path 描述，检查文档结构是否变化`)
  }

  for (const [path] of Object.entries(paths)) {
    if (!path.startsWith('/public/api/')) continue
    // P1-7：公开 API 规范路径为 /public/api/v1/*；旧未版本化路径在文档中由同名 v1 路径覆盖即可。
    const canonical = path.startsWith('/public/api/v1/') ? path : path.replace('/public/api/', '/public/api/v1/')
    const candidates = [path, canonical]
    if (!candidates.some((c) => html.includes(c))) {
      // 例子里的占位路径（如 mylink/renew）也算文档覆盖
      const loose = canonical.replace(/\{[^}]+\}/g, '').replace(/\/+$/, '')
      if (!html.includes(loose)) {
        errors.push(`openapi.json 公开路由缺少 ${d.label} 文档：${path}（规范路径 ${canonical}）`)
      }
    }
  }

  if (d.lang === 'en') {
    // 英文版只允许顶栏语言切换链接出现中文。
    const body = html.slice(html.indexOf('<body'))
    const text = body.replace(/<script[\s\S]*?<\/script>/g, ' ').replace(/<[^>]+>/g, ' ')
    const cjk = [...new Set((text.match(/[\u4e00-\u9fff]+/g) || []))].filter((w) => w !== '中文')
    if (cjk.length) {
      errors.push(`api.en.html 正文残留中文：${cjk.slice(0, 8).join(' / ')}`)
    }
  }
}

// 中英文端点集合必须逐条一致。
const zhSet = seenByDoc.get('api.html') || new Set()
const enSet = seenByDoc.get('api.en.html') || new Set()
for (const ep of zhSet) {
  if (!enSet.has(ep)) errors.push(`api.en.html 缺少 api.html 中的端点引用：${ep}`)
}
for (const ep of enSet) {
  if (!zhSet.has(ep)) errors.push(`api.html 缺少 api.en.html 中的端点引用：${ep}`)
}

if (errors.length) {
  console.error('API 文档一致性检查失败：')
  for (const e of errors) console.error(' - ' + e)
  process.exit(1)
}
const publicCount = Object.keys(paths).filter((p) => p.startsWith('/public/api/')).length
console.log(
  `API 文档一致性检查通过：中英文各 ${zhSet.size} 条方法/路径引用且完全一致，${publicCount} 条公开路由两份文档全覆盖`
)
