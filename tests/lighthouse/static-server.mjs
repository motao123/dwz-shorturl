/**
 * 本地静态服务：把 frontend/dist 按 SPA 规则（/admin/* -> index.html，
 * /member/* -> member.html）托管起来，供 Lighthouse 抓取。
 *
 * 与 tests/ui/browser_regression.py 里的 Python 服务保持同一套路由语义，
 * 这样「浏览器回归」与「Lighthouse 门禁」看的是同一份产物、同一套路径映射。
 */
import http from 'node:http'
import { createReadStream, existsSync, statSync, readFileSync } from 'node:fs'
import { join, normalize, extname } from 'node:path'

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.ico': 'image/x-icon',
  '.woff2': 'font/woff2',
  '.webmanifest': 'application/manifest+json'
}

export function startStaticServer({ root, port = 0, extraFiles = {} }) {
  const server = http.createServer((req, res) => {
    const urlPath = decodeURIComponent((req.url || '/').split('?')[0])

    // 静态托管没有后端：API 路径统一按「未登录」的 401 JSON 回复，而不是回落成
    // index.html（回落会让前端把 HTML 当成 JSON 解析，路由守卫拿到一个"像已登录"
    // 的假状态，页面直接跳 403 —— Lighthouse 就会去审一个错误页的分数）。
    if (urlPath.startsWith('/admin/api/') || urlPath.startsWith('/member/api/')) {
      res.writeHead(401, { 'Content-Type': 'application/json; charset=utf-8' })
      res.end(JSON.stringify({ code: 401, msg: 'unauthorized', data: null }))
      return
    }

    let filePath
    if (extraFiles[urlPath]) {
      // 仓库根的静态文件（robots.txt / site.webmanifest）：生产由 nginx 从
      // web 根直接下发，这里照搬，避免 Lighthouse 因为「拿到的是 index.html」
      // 报 robots.txt 非法而让 SEO 分数失真。
      filePath = extraFiles[urlPath]
    } else if (urlPath.startsWith('/assets/') || urlPath.startsWith('/admin/assets/') || urlPath.startsWith('/member/assets/')) {
      const rel = urlPath.replace(/^\/(admin|member)\/assets\//, '/assets/')
      filePath = join(root, normalize(rel))
    } else if (urlPath.startsWith('/admin')) {
      filePath = join(root, 'index.html')
    } else if (urlPath.startsWith('/member')) {
      filePath = join(root, 'member.html')
    } else {
      filePath = join(root, 'index.html')
    }
    // 目录穿越防护：解析后的路径必须仍在 root 之内
    if (!normalize(filePath).startsWith(normalize(root))) {
      res.writeHead(403).end('forbidden')
      return
    }
    if (!existsSync(filePath) || !statSync(filePath).isFile()) {
      res.writeHead(404, { 'Content-Type': 'text/plain; charset=utf-8' }).end('not found')
      return
    }
    res.writeHead(200, {
      'Content-Type': MIME[extname(filePath)] || 'application/octet-stream',
      'Cache-Control': 'public, max-age=3600'
    })
    createReadStream(filePath).pipe(res)
  })

  return new Promise((resolve) => {
    server.listen(port, '127.0.0.1', () => {
      const addr = server.address()
      resolve({ port: addr.port, close: () => server.close() })
    })
  })
}
