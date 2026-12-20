// DWZ ShortURL 浏览器扩展弹窗：调用公开 API v1 创建短链。
const $ = (id) => document.getElementById(id)

async function loadSettings() {
  const { baseUrl = 'http://localhost', apiKey = '' } = await chrome.storage.sync.get(['baseUrl', 'apiKey'])
  return { baseUrl: String(baseUrl).replace(/\/+$/, ''), apiKey: String(apiKey) }
}

function setStatus(text, isError = false) {
  const el = $('status')
  el.textContent = text
  el.classList.toggle('error', isError)
}

async function init() {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true })
  if (tab && tab.url) $('url').value = tab.url
}

$('open-options').addEventListener('click', () => chrome.runtime.openOptionsPage())

$('submit').addEventListener('click', async () => {
  const url = $('url').value.trim()
  if (!url) return setStatus('请填写目标网址', true)
  const { baseUrl, apiKey } = await loadSettings()
  if (!apiKey) return setStatus('请先在「设置」中填写服务地址与 API 密钥', true)
  $('submit').disabled = true
  setStatus('正在生成…')
  try {
    const body = { url }
    const custom = $('custom').value.trim()
    if (custom) body.custom = custom
    const res = await fetch(baseUrl + '/public/api/v1/short-urls', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-API-Key': apiKey, Accept: 'application/json' },
      body: JSON.stringify(body)
    })
    const payload = await res.json()
    if (!res.ok || !payload || payload.code !== 0) {
      throw new Error((payload && payload.msg) || ('HTTP ' + res.status))
    }
    $('short-url').value = payload.data.short_url
    $('result').hidden = false
    setStatus('已生成短链')
  } catch (err) {
    setStatus('生成失败：' + (err instanceof Error ? err.message : String(err)), true)
  } finally {
    $('submit').disabled = false
  }
})

$('copy').addEventListener('click', async () => {
  try {
    await navigator.clipboard.writeText($('short-url').value)
    setStatus('已复制到剪贴板')
  } catch {
    $('short-url').select()
    setStatus('请按 Ctrl/Cmd+C 复制', true)
  }
})

init()
