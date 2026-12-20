const $ = (id) => document.getElementById(id)

chrome.storage.sync.get(['baseUrl', 'apiKey']).then(({ baseUrl = '', apiKey = '' }) => {
  $('base-url').value = baseUrl
  $('api-key').value = apiKey
})

$('save').addEventListener('click', async () => {
  const baseUrl = $('base-url').value.trim().replace(/\/+$/, '')
  const apiKey = $('api-key').value.trim()
  if (!baseUrl || !apiKey) {
    $('status').textContent = '请填写服务地址与 API 密钥'
    $('status').classList.add('error')
    return
  }
  await chrome.storage.sync.set({ baseUrl, apiKey })
  $('status').textContent = '已保存'
  $('status').classList.remove('error')
})
