<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { DocumentCopy, CopyDocument } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { copyText } from '@/utils/clipboard'

// 示例里的站点地址取当前部署自身的源：管理台本来就挂在运维自己的域上，
// 写死上游域名会让每一条被复制出去的 curl 命令都打到第三方的站点（#20）。
const baseUrl = typeof location === 'undefined' ? 'https://your-domain.com' : location.origin
const activeTab = ref<'create' | 'errors'>('create')

const curlExample = `# 创建短链（需 API 密钥）
curl -X POST '${baseUrl}/public/api/short-urls' \\
  -H 'Content-Type: application/json' \\
  -H 'X-API-Key: dwz_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx' \\
  -d '{
    "url": "https://example.com/very/long/path",
    "custom": "",
    "expire_days": 0
  }'`

const responseExample = `{
  "code": 0,
  "msg": "success",
  "data": {
    "uid": "aB3x9",
    "short_url": "${baseUrl}/aB3x9",
    "long_url": "https://example.com/very/long/path",
    "expire_at": null,
    "created_at": "2026-08-03T14:00:00+08:00"
  }
}`

const curlBatchExample = `# 批量创建短链（每次条数由后台 batch.max_urls 配置，默认 100，上限 1000）
curl -X POST '${baseUrl}/public/api/short-urls/batch' \\
  -H 'Content-Type: application/json' \\
  -H 'X-API-Key: dwz_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx' \\
  -d '{
    "urls": [
      "https://example.com/a",
      "https://example.com/b"
    ]
  }'`

const batchResponseExample = `{
  "code": 0,
  "msg": "success",
  "data": {
    "results": [
      { "uid": "aB3x9", "short_url": "${baseUrl}/aB3x9", "long_url": "https://example.com/a" },
      { "uid": "cD7k2", "short_url": "${baseUrl}/cD7k2", "long_url": "https://example.com/b" }
    ],
    "errors": [],
    "total": 2
  }
}`

const javaExample = `// Java (OkHttp)
OkHttpClient client = new OkHttpClient();
RequestBody body = new RequestBody.Builder()
    .setBody("{\\"url\\":\\"https://example.com/a\\"}")
    .build();
Request req = new Request.Builder()
    .url("${baseUrl}/public/api/short-urls")
    .header("X-API-Key", "dwz_xxx")
    .post(body)
    .build();`

const jsExample = `// JavaScript (fetch)
const res = await fetch('${baseUrl}/public/api/short-urls', {
  method: 'POST',
  headers: {
    'Content-Type': 'application/json',
    'X-API-Key': 'dwz_xxx'
  },
  body: JSON.stringify({ url: 'https://example.com/a' })
});
const data = await res.json();
console.log(data.short_url); // 短链`

const pythonExample = `# Python (requests)
import requests
r = requests.post('${baseUrl}/public/api/short-urls',
    headers={'X-API-Key': 'dwz_xxx'},
    json={'url': 'https://example.com/a'})
print(r.json()['data']['short_url'])`

const errorCodes = [
  ['40100', '未提供或无效的 API 密钥'],
  ['40100', 'API 密钥已吊销或过期'],
  ['40000', '请求参数错误（如 url 缺失）'],
  ['42200', 'URL 格式非法或包含违规内容'],
  ['42900', '触发限流（每分钟配额用尽）']
]

async function copy(text: string) {
  try {
    await copyText(text)
    ElMessage.success('已复制')
  } catch {
    ElMessage.error('复制失败')
  }
}

/* ---------------- 在线调试 Try it（v1.18） ---------------- */
interface TryItEndpoint {
  value: string
  method: 'GET' | 'POST' | 'DELETE'
  path: string
  label: string
  needPath?: boolean
  pathLabel?: string
  hasBody?: boolean
  defaultQuery?: string
  defaultBody?: string
}

const TRYIT_ENDPOINTS: TryItEndpoint[] = [
  {
    value: 'POST /public/api/v1/short-urls',
    method: 'POST',
    path: '/public/api/v1/short-urls',
    label: '创建短链',
    hasBody: true,
    defaultBody: '{\n  "url": "https://example.com/from-tryit"\n}'
  },
  {
    value: 'GET /public/api/v1/short-urls',
    method: 'GET',
    path: '/public/api/v1/short-urls',
    label: '短链列表',
    defaultQuery: 'page=1&per_page=20'
  },
  {
    value: 'GET /public/api/v1/short-urls/{uid}',
    method: 'GET',
    path: '/public/api/v1/short-urls/{uid}',
    label: '短链详情',
    needPath: true,
    pathLabel: '短码 uid'
  },
  {
    value: 'DELETE /public/api/v1/short-urls/{uid}',
    method: 'DELETE',
    path: '/public/api/v1/short-urls/{uid}',
    label: '删除短链',
    needPath: true,
    pathLabel: '短码 uid'
  },
  {
    value: 'GET /public/api/v1/analytics/overview',
    method: 'GET',
    path: '/public/api/v1/analytics/overview',
    label: '统计概览'
  },
  {
    value: 'GET /public/api/v1/analytics/top',
    method: 'GET',
    path: '/public/api/v1/analytics/top',
    label: '点击 Top N',
    defaultQuery: 'limit=10'
  },
  {
    value: 'GET /public/api/v1/analytics/links/{id}',
    method: 'GET',
    path: '/public/api/v1/analytics/links/{id}',
    label: '单链统计',
    needPath: true,
    pathLabel: '短链数字 ID'
  }
]

const tryitEndpoint = ref(TRYIT_ENDPOINTS[0].value)
const tryitKey = ref('')
const tryitPath = ref('')
const tryitQuery = ref('')
const tryitBody = ref(TRYIT_ENDPOINTS[0].defaultBody ?? '')
const tryitLoading = ref(false)
const tryitStatus = ref<number | null>(null)
const tryitResult = ref('')
const tryitError = ref('')
const tryitKeyValue = computed(() => localStorage.getItem('dwz_tryit_last_key') || '')

const currentTryit = computed(() => TRYIT_ENDPOINTS.find((e) => e.value === tryitEndpoint.value) ?? TRYIT_ENDPOINTS[0])

function handleTryitEndpointChange() {
  const ep = currentTryit.value
  tryitPath.value = ''
  tryitQuery.value = ep.defaultQuery ?? ''
  tryitBody.value = ep.defaultBody ?? ''
  tryitStatus.value = null
  tryitResult.value = ''
  tryitError.value = ''
}

async function sendTryit() {
  const ep = currentTryit.value
  tryitError.value = ''
  tryitResult.value = ''
  tryitStatus.value = null
  let path = ep.path
  if (ep.needPath) {
    const param = tryitPath.value.trim()
    if (!param) {
      tryitError.value = `请填写${ep.pathLabel ?? '路径参数'}`
      return
    }
    path = path.replace(/\{[^}]+\}/, encodeURIComponent(param))
  }
  const qs = tryitQuery.value.trim().replace(/^\?/, '')
  const url = `${baseUrl}${path}${qs ? '?' + qs : ''}`
  const key = tryitKey.value.trim() || tryitKeyValue.value
  if (!key) {
    tryitError.value = '请先填写 API 密钥（X-API-Key）'
    return
  }
  try {
    localStorage.setItem('dwz_tryit_last_key', key)
  } catch {
    /* 隐私模式下 localStorage 可能不可用，忽略 */
  }
  tryitLoading.value = true
  try {
    const headers: Record<string, string> = { Accept: 'application/json', 'X-API-Key': key }
    const init: RequestInit = { method: ep.method, headers, credentials: 'omit' }
    if (ep.hasBody && tryitBody.value.trim()) {
      headers['Content-Type'] = 'application/json'
      init.body = tryitBody.value
    }
    const res = await fetch(url, init)
    tryitStatus.value = res.status
    const text = await res.text()
    try {
      tryitResult.value = JSON.stringify(JSON.parse(text), null, 2)
    } catch {
      tryitResult.value = text
    }
  } catch (err) {
    tryitError.value = err instanceof Error ? err.message : '请求失败（请检查网络或 CORS）'
  } finally {
    tryitLoading.value = false
  }
}

onMounted(() => {
  const saved = localStorage.getItem('dwz_tryit_last_key')
  if (saved) tryitKey.value = saved
})
</script>

<template>
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">API 文档</h1>
        <p class="app-page__desc">通过 API 密钥调用公开接口，程序化创建短链</p>
      </div>
      <el-button :icon="DocumentCopy" @click="copy(curlExample)">复制示例</el-button>
    </div>

    <div class="docs-grid">
      <!-- 快速开始 -->
      <section class="app-card app-card--content">
        <h3 class="card-title">快速开始</h3>
        <ol class="steps">
          <li>在「API 密钥」页创建密钥，复制一次性明文（仅显示一次）</li>
          <li>请求时在 <code>X-API-Key</code> 请求头携带密钥</li>
          <li>调用 <code>POST /public/api/short-urls</code> 创建短链</li>
        </ol>
      </section>

      <!-- 认证 -->
      <section class="app-card app-card--content">
        <h3 class="card-title">认证方式</h3>
        <p class="desc">公开接口使用 API 密钥鉴权，通过请求头传递：</p>
        <pre class="code-block"><code>X-API-Key: dwz_xxxxxxxx...      # 推荐
Authorization: Bearer dwz_xxx    # 兼容</code></pre>
        <p class="desc hint">密钥在「API 密钥」页创建。密钥明文仅创建时展示一次，请妥善保管。</p>
      </section>

      <!-- 接口 -->
      <section class="app-card app-card--content wide">
        <h3 class="card-title">接口：创建短链</h3>
        <pre class="code-block"><code>POST {{ baseUrl }}/public/api/short-urls</code></pre>

        <el-tabs v-model="activeTab">
          <el-tab-pane label="请求示例" name="create">
            <h4>cURL</h4>
            <div class="code-wrap">
              <pre class="code-block"><code>{{ curlExample }}</code></pre>
              <el-button
                class="copy-btn"
                :icon="CopyDocument"
                circle
                size="small"
                aria-label="复制示例"
                title="复制"
                @click="copy(curlExample)"
              />
            </div>
            <h4>响应</h4>
            <pre class="code-block"><code>{{ responseExample }}</code></pre>
          </el-tab-pane>

          <el-tab-pane label="多语言示例" name="languages">
            <h4>JavaScript</h4>
            <pre class="code-block"><code>{{ jsExample }}</code></pre>
            <h4>Python</h4>
            <pre class="code-block"><code>{{ pythonExample }}</code></pre>
            <h4>Java</h4>
            <pre class="code-block"><code>{{ javaExample }}</code></pre>
          </el-tab-pane>

          <el-tab-pane label="请求参数" name="params">
            <el-table
              :data="[
                { name: 'url', type: 'string', required: '是', desc: '目标长网址，http/https，≤2048 字符' },
                {
                  name: 'custom',
                  type: 'string',
                  required: '否',
                  desc: '自定义短码，1-3 段、每段 3-16 位小写字母/数字/连字符/下划线（如 promo/2026；首字符须为字母或数字，保留路径除外）'
                },
                { name: 'expire_days', type: 'int', required: '否', desc: '有效期天数：0 / 1 / 7 / 30 / 365' },
                { name: 'domain_id', type: 'int', required: '否', desc: '指定域名 ID（可选）' }
              ]"
              size="small"
              stripe
            >
              <el-table-column prop="name" label="参数" width="120" />
              <el-table-column prop="type" label="类型" width="90" />
              <el-table-column prop="required" label="必填" width="70" />
              <el-table-column prop="desc" label="说明" />
            </el-table>
          </el-tab-pane>

          <el-tab-pane label="错误码" name="errors">
            <el-table :data="errorCodes" size="small" stripe>
              <el-table-column prop="0" label="Code" width="100" />
              <el-table-column prop="1" label="说明" />
            </el-table>
          </el-tab-pane>
        </el-tabs>
      </section>

      <!-- 批量创建 -->
      <section class="app-card app-card--content wide">
        <h3 class="card-title">接口：批量创建短链</h3>
        <pre class="code-block"><code>POST {{ baseUrl }}/public/api/short-urls/batch</code></pre>
        <div class="code-wrap">
          <pre class="code-block"><code>{{ curlBatchExample }}</code></pre>
          <el-button
            class="copy-btn"
            :icon="CopyDocument"
            circle
            size="small"
            aria-label="复制批量示例"
            title="复制"
            @click="copy(curlBatchExample)"
          />
        </div>
        <h4>响应</h4>
        <pre class="code-block"><code>{{ batchResponseExample }}</code></pre>
        <h4>请求参数</h4>
        <el-table
          :data="[
            {
              name: 'urls',
              type: 'string[]',
              required: '是',
              desc: '目标网址数组，每项 http/https，条数上限取后台 batch.max_urls（默认 100，上限 1000）'
            }
          ]"
          size="small"
          stripe
        >
          <el-table-column prop="name" label="参数" width="120" />
          <el-table-column prop="type" label="类型" width="110" />
          <el-table-column prop="required" label="必填" width="70" />
          <el-table-column prop="desc" label="说明" />
        </el-table>
        <p class="desc hint">响应中 <code>results</code> 为成功项，<code>errors</code> 为失败原因，逐条对应。</p>
      </section>

      <!-- 在线调试 Try it（v1.18） -->
      <section class="app-card app-card--content wide" data-testid="tryit-card">
        <h3 class="card-title">在线调试（Try it）</h3>
        <p class="desc">
          选择公开 API v1 端点，填写 API
          密钥后可直接在当前站点发起真实请求并查看响应（密钥仅保存在本机浏览器，不会上传到服务器）。
        </p>
        <div class="tryit-grid">
          <label class="tryit-field">
            <span class="tryit-label">端点</span>
            <el-select v-model="tryitEndpoint" data-testid="tryit-endpoint" @change="handleTryitEndpointChange">
              <el-option
                v-for="ep in TRYIT_ENDPOINTS"
                :key="ep.value"
                :label="`${ep.method} ${ep.path} · ${ep.label}`"
                :value="ep.value"
              />
            </el-select>
          </label>
          <label class="tryit-field">
            <span class="tryit-label">API 密钥（X-API-Key）</span>
            <el-input
              v-model="tryitKey"
              type="password"
              show-password
              placeholder="dwz_xxxxxxxxxxxxxxxx"
              data-testid="tryit-apikey"
            />
          </label>
          <label v-if="currentTryit.needPath" class="tryit-field">
            <span class="tryit-label">{{ currentTryit.pathLabel }}</span>
            <el-input v-model="tryitPath" placeholder="例如 abc123 / 42" data-testid="tryit-path" />
          </label>
          <label class="tryit-field">
            <span class="tryit-label">查询参数（可选，k=v&k2=v2）</span>
            <el-input v-model="tryitQuery" placeholder="page=1&per_page=20" data-testid="tryit-query" />
          </label>
        </div>
        <div v-if="currentTryit.hasBody" class="tryit-body-wrap">
          <span class="tryit-label">请求体（JSON）</span>
          <el-input v-model="tryitBody" type="textarea" :rows="5" class="mono" data-testid="tryit-body" />
        </div>
        <div class="tryit-actions">
          <el-button type="primary" :loading="tryitLoading" data-testid="tryit-send" @click="sendTryit"
            >发送请求</el-button
          >
          <span
            v-if="tryitStatus !== null"
            class="tryit-status"
            :class="tryitStatus >= 200 && tryitStatus < 300 ? 'tryit-status--ok' : 'tryit-status--bad'"
            data-testid="tryit-status"
            >HTTP {{ tryitStatus }}</span
          >
        </div>
        <p v-if="tryitError" class="tryit-error" data-testid="tryit-error">{{ tryitError }}</p>
        <pre
          v-if="tryitResult"
          class="code-block tryit-result"
          data-testid="tryit-result"
        ><code>{{ tryitResult }}</code></pre>
      </section>
    </div>
  </div>
</template>

<style scoped>
/* 显式两列：auto-fit + .wide(1/-1) 会在宽屏生成大量空轨道
   （1440 空 1 列、1920 空 3 列、2560 空 5 列），导致两张说明卡靠左、右侧大片空白。 */
.docs-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
}

.docs-grid .wide {
  grid-column: 1 / -1;
}

@media (max-width: 900px) {
  .docs-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}

.card-title {
  margin: 0 0 12px;
  font-size: 15px;
  font-weight: 700;
  color: var(--dwz-ink);
}

.steps {
  margin: 0;
  padding-left: 20px;
}

.steps li {
  margin-bottom: 8px;
  font-size: 13px;
  color: var(--dwz-text);
}

.desc {
  margin: 0 0 10px;
  font-size: 13px;
  color: var(--dwz-text);
}

.desc.hint {
  color: var(--dwz-text-dim);
  font-size: 12px;
}

.code-block {
  margin: 0 0 12px;
  padding: 12px 14px;
  background: #0f2328;
  color: #d7ecea;
  border-radius: 8px;
  font-family: 'JetBrains Mono', 'SF Mono', Consolas, monospace;
  font-size: 12.5px;
  line-height: 1.6;
  overflow-x: auto;
  white-space: pre;
}

.code-block code {
  font-family: inherit;
}

.code-wrap {
  position: relative;
}

/* 右侧为悬浮复制按钮留白，避免长行首行命令被按钮遮挡 */
.code-wrap .code-block {
  padding-right: 48px;
}

.copy-btn {
  position: absolute;
  top: 8px;
  right: 8px;
}

h4 {
  margin: 14px 0 8px;
  font-size: 13px;
  color: var(--dwz-text-dim);
}

.tryit-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px 16px;
  margin-top: 12px;
}

.tryit-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.tryit-label {
  font-size: 12.5px;
  color: var(--el-text-color-secondary);
}

.tryit-body-wrap {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin-top: 12px;
}

.tryit-actions {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-top: 12px;
}

.tryit-status {
  font-size: 13px;
  font-weight: 700;
}

.tryit-status--ok {
  color: var(--el-color-success);
}

.tryit-status--bad {
  color: var(--el-color-danger);
}

.tryit-error {
  margin: 10px 0 0;
  font-size: 13px;
  color: var(--el-color-danger);
}

.tryit-result {
  margin-top: 12px;
  max-height: 360px;
  overflow: auto;
}

@media (max-width: 900px) {
  .tryit-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
