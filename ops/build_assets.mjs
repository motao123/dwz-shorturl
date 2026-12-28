#!/usr/bin/env node
// 零依赖静态资源构建（Node 版，替代已删除的 migrations/build_assets.php）：
// 压缩 assets 下的 CSS/JS 并注入内容哈希版本号。
//
// 用法：
//   node ops/build_assets.mjs            # 构建（写入 assets/*.min.css|min.js）
//   node ops/build_assets.mjs --check    # 只校验产物与版本号是否为最新（CI 用，不写文件）
//
// 同步副本（必须字节一致，改动后由本脚本同步）：
//   assets/brand.css -> backend/internal/handler/brand_page.css（Go go:embed 内联品牌页样式）
//   index.html       -> backend/internal/handler/web_index.html（Go go:embed 首页模板）
import { createHash } from 'node:crypto'
import { existsSync, readFileSync, writeFileSync, mkdirSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const assetsDir = resolve(root, 'assets')

const targets = {
  'tokens.css': 'tokens.min.css',
  'app.css': 'app.min.css',
  'app.js': 'app.min.js',
  'api.css': 'api.min.css',
  'brand.css': 'brand.min.css',
  'stats.css': 'stats.min.css'
}

// 需要与 Go 内嵌副本保持字节一致的同步关系。
// index.html 的同步在 HTML 版本号注入之后进行（见文件末尾）。
const syncAfterAssets = [['assets/brand.css', 'backend/internal/handler/brand_page.css']]

const checkOnly = process.argv.includes('--check')
const options = {}
let changed = false

// 保守压缩 CSS：移除注释（保留 /*! 版权注释）、折叠空白、去掉行内多余空格。
function minifyCSS(css) {
  css = css.replace(/\/\*(?!!)[^*]*\*+(?:[^/*][^*]*\*+)*\//g, '')
  css = css.replace(/\s+/g, ' ')
  css = css.replace(/\s*([{}:;,>~+])\s*/g, '$1')
  css = css.replace(/;}/g, '}')
  return css.trim()
}

// 保守压缩 JS：状态机删除注释并折叠空白，正确处理字符串/模板串与正则字面量
// （正则里的 // 不能被误判为行注释）。与旧 PHP 实现逐字节等价（以 latin1
// 字符串承载原始字节，避免 UTF-8 多字节被按字符截断）。
function minifyJS(js) {
  const len = js.length
  let out = ''
  let i = 0
  let prev = ''
  const regexAllowedAfter = new Set(['', '(', ',', '=', ':', '[', '!', '&', '|', '?', '{', '}', ';', '+', '-', '*', '%', '~', '^', '<', '>', '\n'])

  while (i < len) {
    const c = js[i]
    const n = i + 1 < len ? js[i + 1] : ''

    // 行注释
    if (c === '/' && n === '/') {
      while (i < len && js[i] !== '\n') i++
      continue
    }
    // 块注释（保留 /*! 版权注释）
    if (c === '/' && n === '*') {
      const keep = i + 2 < len && js[i + 2] === '!'
      const end = js.indexOf('*/', i + 2)
      if (end === -1) break
      if (keep) {
        out += js.slice(i, end + 2)
        prev = '/'
      }
      i = end + 2
      continue
    }
    // 正则字面量：仅当上一个 token 允许正则时才按正则解析
    if (c === '/' && regexAllowedAfter.has(prev)) {
      out += c
      i++
      let inClass = false
      while (i < len) {
        const ch = js[i]
        out += ch
        if (ch === '\\') {
          i++
          if (i < len) out += js[i]
          i++
          continue
        }
        if (ch === '[') inClass = true
        else if (ch === ']') inClass = false
        else if (ch === '/' && !inClass) {
          i++
          break
        }
        i++
      }
      while (i < len && /[a-z]/i.test(js[i])) {
        out += js[i]
        i++
      }
      prev = '/'
      continue
    }
    // 字符串 / 模板串
    if (c === '"' || c === "'" || c === '`') {
      const quote = c
      out += c
      i++
      while (i < len) {
        const ch = js[i]
        out += ch
        if (ch === '\\') {
          i++
          if (i < len) out += js[i]
          i++
          continue
        }
        if (ch === quote) {
          i++
          break
        }
        i++
      }
      prev = quote
      continue
    }
    // 折叠空白（保留换行，规避 ASI 风险）
    if (c === ' ' || c === '\t' || c === '\r' || c === '\n') {
      let j = i
      let sawNewline = false
      while (j < len && (js[j] === ' ' || js[j] === '\t' || js[j] === '\r' || js[j] === '\n')) {
        if (js[j] === '\n') sawNewline = true
        j++
      }
      out += sawNewline ? '\n' : ' '
      i = j
      continue
    }
    out += c
    prev = c
    i++
  }
  out = out.replace(/\n{2,}/g, '\n')
  return out.trim()
}

function readText(rel) {
  return readFileSync(resolve(root, rel), 'utf8')
}

function readBytesAsLatin1(absPath) {
  return readFileSync(absPath).toString('latin1')
}

function writeLatin1(absPath, str) {
  writeFileSync(absPath, Buffer.from(str, 'latin1'))
}

function failStale(msg) {
  process.stderr.write(msg + '\n')
  process.exit(1)
}

for (const [src, dest] of syncAfterAssets) {
  const srcPath = resolve(root, src)
  const destPath = resolve(root, dest)
  if (!existsSync(srcPath)) failStale(`missing source: ${src}`)
  const body = readFileSync(srcPath)
  if (checkOnly) {
    const current = existsSync(destPath) ? readFileSync(destPath) : Buffer.alloc(0)
    if (!current.equals(body)) failStale(`stale: ${dest} (run: node ops/build_assets.mjs)`)
    continue
  }
  const current = existsSync(destPath) ? readFileSync(destPath) : null
  if (!current || !current.equals(body)) {
    writeFileSync(destPath, body)
    process.stdout.write(`synced ${src} -> ${dest}\n`)
  }
}

for (const [src, dest] of Object.entries(targets)) {
  const srcPath = resolve(assetsDir, src)
  if (!existsSync(srcPath)) failStale(`missing source: ${src}`)
  const raw = readBytesAsLatin1(srcPath)
  const min = src.endsWith('.js') ? minifyJS(raw) : minifyCSS(raw)
  const hash = createHash('sha1').update(Buffer.from(min, 'latin1')).digest('hex').slice(0, 8)
  options[src] = hash
  const destPath = resolve(assetsDir, dest)
  const banner = `/* ${src} @${hash} - generated by ops/build_assets.mjs, do not edit */\n`
  const expected = banner + min + '\n'

  if (checkOnly) {
    const current = existsSync(destPath) ? readFileSync(destPath).toString('latin1') : ''
    if (current !== expected) failStale(`stale: ${dest} (run: node ops/build_assets.mjs)`)
    continue
  }
  writeLatin1(destPath, expected)
  const saved = raw.length - min.length
  process.stdout.write(
    `${src.padEnd(12)} -> ${dest.padEnd(16)} ${String(raw.length).padStart(6)} -> ${String(min.length).padStart(6)} bytes (v=${hash})\n`
  )
  changed = true
}

if (checkOnly) {
  // index.html 与 Go 内嵌模板必须字节一致（模板在版本号注入之后同步）。
  const indexBody = readFileSync(resolve(root, 'index.html'))
  const embedded = resolve(root, 'backend/internal/handler/web_index.html')
  const current = existsSync(embedded) ? readFileSync(embedded) : Buffer.alloc(0)
  if (!current.equals(indexBody)) failStale('stale: backend/internal/handler/web_index.html (run: node ops/build_assets.mjs)')
  process.stdout.write('assets up to date\n')
  process.exit(0)
}

// 把产物引用与内容哈希版本注入静态页面，消除手工维护的 ?v= 漂移。
const htmlFiles = ['index.html', 'api.html', 'api.en.html', 'report.html', '404.html']
const replacements = [
  [/\.\/assets\/tokens(?:\.min)?\.css(?:\?v=[^"']*)?/g, `./assets/tokens.min.css?v=${options['tokens.css']}`],
  [/\.\/assets\/app\.min\.css(?:\?v=[^"']*)?|\.\/assets\/app\.css(?:\?v=[^"']*)?/g, `./assets/app.min.css?v=${options['app.css']}`],
  [/\.\/assets\/app\.min\.js(?:\?v=[^"']*)?|\.\/assets\/app\.js(?:\?v=[^"']*)?/g, `./assets/app.min.js?v=${options['app.js']}`],
  [/\.\/assets\/api\.min\.css(?:\?v=[^"']*)?|\.\/assets\/api\.css(?:\?v=[^"']*)?/g, `./assets/api.min.css?v=${options['api.css']}`],
  [/\.\/assets\/brand\.min\.css(?:\?v=[^"']*)?|\.\/assets\/brand\.css(?:\?v=[^"']*)?/g, `./assets/brand.min.css?v=${options['brand.css']}`],
  [/\.\/assets\/stats\.min\.css(?:\?v=[^"']*)?|\.\/assets\/stats\.css(?:\?v=[^"']*)?/g, `./assets/stats.min.css?v=${options['stats.css']}`]
]
for (const htmlFile of htmlFiles) {
  const htmlPath = resolve(root, htmlFile)
  if (!existsSync(htmlPath)) continue
  const original = readFileSync(htmlPath, 'utf8')
  let html = original
  for (const [re, repl] of replacements) html = html.replace(re, repl)
  if (html !== original) {
    writeFileSync(htmlPath, html)
    process.stdout.write(`versioned: ${htmlFile}\n`)
  }
}

// index.html -> Go 内嵌首页模板（必须在版本号注入之后同步）。
const embedded = resolve(root, 'backend/internal/handler/web_index.html')
const indexBody = readFileSync(resolve(root, 'index.html'))
const prevEmbedded = existsSync(embedded) ? readFileSync(embedded) : null
if (!prevEmbedded || !prevEmbedded.equals(indexBody)) {
  writeFileSync(embedded, indexBody)
  process.stdout.write('synced index.html -> backend/internal/handler/web_index.html\n')
}

// 供服务端模板/测试读取的版本清单
mkdirSync(assetsDir, { recursive: true })
writeFileSync(
  resolve(assetsDir, 'manifest.json'),
  JSON.stringify({ generated_at: new Date().toISOString(), versions: options }, null, 2) + '\n'
)
process.stdout.write('manifest written: assets/manifest.json\n')
void changed
