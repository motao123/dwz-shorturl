(function () {
  'use strict';

  // 批量上限。默认 100 与服务端配置缺省一致；登录后由会员中心会话下发的
  // batch_max 覆盖（#50）——此前这里写死，管理员把 batch.max_urls 调大也没用。
  var MAX_BATCH_ITEMS = 100;
  var REQUEST_TIMEOUT = 20000;
  // 自定义短码规则（v1.27，与后端/pkg 及 includes/function.php 一致）：
  // 3-16 位小写字母、数字、连字符或下划线，以字母或数字开头；顶层保留路径不可用。
  // v1.28：1-3 段、每段 3-16 位；额外路径由短链的 forward_path 开关决定是否转发（app.js 不处理）
  var CUSTOM_CODE_PATTERN = /^[a-z0-9][a-z0-9_-]{2,15}(\/[a-z0-9][a-z0-9_-]{2,15}){0,2}$/;
  var RESERVED_SHORT_CODES = ['admin', 'api', 'assets', 'backend', 'bio', 'deploy', 'docs', 'frontend', 'health', 'includes', 'logs', 'media', 'member', 'metrics', 'migrations', 'ops', 'public', 'scim', 'site'];
  function isValidCustomCode(code) {
    return code === '' || (CUSTOM_CODE_PATTERN.test(code) && RESERVED_SHORT_CODES.indexOf(code) === -1);
  }
  var statusTimer = null;
  var lastFocusedElement = null;

  var singleForm = document.getElementById('shorten-form');
  var singleGate = document.getElementById('single-gate');
  var batchForm = document.getElementById('batch-form');
  var urlInput = document.getElementById('inputContent');
  var customInput = document.getElementById('customCode');
  var passwordInput = document.getElementById('linkPassword');
  var expireSelect = document.getElementById('expireDays');
  var singleButton = document.getElementById('shortify');
  var batchInput = document.getElementById('batchInput');
  var batchButton = document.getElementById('batchBtn');
  var batchCount = document.getElementById('batch-count');
  var batchResults = document.getElementById('batchResult');
  var batchList = document.getElementById('batch-list');
  var batchSummary = document.getElementById('batch-summary');
  var statusBox = document.getElementById('status');
  var statusAlert = document.getElementById('status-alert');
  var statusText = document.getElementById('status-text');
  var statusAlertText = document.getElementById('status-alert-text');
  var statusClose = document.getElementById('status-close');
  var statusAlertClose = document.getElementById('status-alert-close');
  var domainSelect = document.getElementById('domainSelect');
  var domainField = document.getElementById('domain-field');
  var dialogBackdrop = document.getElementById('result-wrap');
  var dialog = dialogBackdrop.querySelector('[role="dialog"]');
  var dialogClose = document.getElementById('dialog-close');
  var resultInput = document.getElementById('gen_result_url');
  var copyButton = document.getElementById('copyBtn');
  var qrButton = document.getElementById('qrBtn');
  var qrBox = document.getElementById('qrcode');
  var previewButton = document.getElementById('preViewBtn');
  var againButton = document.getElementById('againBtn');
  var resultSaveHint = document.getElementById('resultSaveHint');
  var resultSaveLink = document.getElementById('resultSaveLink');

  // 会员 / 登录相关
  var memberBar = document.getElementById('memberBar');
  var memberLoginBtn = document.getElementById('memberLoginBtn');
  var memberUser = document.getElementById('memberUser');
  var memberLogoutBtn = document.getElementById('memberLogoutBtn');

  var navToggle = document.getElementById('navToggle');
  var headerNav = document.getElementById('headerNav');
  var batchGate = document.getElementById('batch-gate');
  var qrDownloadButton = document.getElementById('qrDownloadBtn');

  var memberState = { loggedIn: false, csrf: '', requireReg: false };
  var domainsLoaded = false;

  function endpoint(file) {
    return new URL(file, document.baseURI).toString();
  }

  function setBusy(button, busy, busyText, idleText) {
    button.disabled = busy;
    button.setAttribute('aria-busy', busy ? 'true' : 'false');
    button.firstElementChild && button.firstElementChild !== button.lastElementChild
      ? button.firstElementChild.textContent = busy ? busyText : idleText
      : button.textContent = busy ? busyText : idleText;
  }

  // 关闭全部 toast 并清掉待执行定时器
  function hideToast() {
    window.clearTimeout(statusTimer);
    statusBox.hidden = true;
    statusAlert.hidden = true;
  }

  // 两个 live region 常驻 DOM（role 不切换），仅切换内容与可见性，
  // 避免 hidden 移除瞬间才注册 role 导致公告丢失。
  function announce(message, isError) {
    window.clearTimeout(statusTimer);
    if (isError) {
      statusBox.hidden = true;
      statusAlertText.textContent = message;
      statusAlert.hidden = false;
      // 错误提示 8s 后自动消失，且提供手动关闭按钮
      statusTimer = window.setTimeout(hideToast, 8000);
    } else {
      statusAlert.hidden = true;
      statusText.textContent = message;
      statusBox.hidden = false;
      statusTimer = window.setTimeout(hideToast, 3000);
    }
  }

  statusClose.addEventListener('click', hideToast);
  statusAlertClose.addEventListener('click', hideToast);

  function normalizeUrl(value) {
    var trimmed = value.trim();
    if (!trimmed) return '';
    if (!/^https?:\/\//i.test(trimmed)) trimmed = 'https://' + trimmed;
    try {
      var parsed = new URL(trimmed);
      return /^https?:$/.test(parsed.protocol) && parsed.hostname ? parsed.toString() : '';
    } catch (error) {
      return '';
    }
  }

  function readError(payload, fallback) {
    if (payload && typeof payload === 'object') {
      return payload.msg || payload.message || (payload.error && (payload.error.message || payload.error)) || fallback;
    }
    return typeof payload === 'string' && payload.trim() ? payload.trim() : fallback;
  }

  function isSuccess(payload) {
    if (!payload || typeof payload !== 'object') return false;
    if (payload.success === true || payload.ok === true) return true;
    if (payload.result === 1 || payload.result === '1') return true;
    return Boolean(payload.code && payload.code !== 0 && payload.code !== '0' && !payload.error);
  }

  function extractShortUrl(payload) {
    if (!payload || typeof payload !== 'object') return '';
    var direct = payload.short_url || payload.shortUrl || payload.url_short || payload.short || (payload.data && (payload.data.short_url || payload.data.shortUrl || payload.data.url));
    if (typeof direct === 'string' && direct.trim()) {
      try { return new URL(direct, document.baseURI).toString(); } catch (error) { return direct; }
    }
    var code = payload.code || payload.short_code || payload.shortCode || (payload.data && (payload.data.code || payload.data.short_code));
    if (code && code !== '0') return new URL(encodeURIComponent(String(code)), document.baseURI).toString();
    return '';
  }

  async function postForm(file, params) {
    var controller = typeof AbortController === 'function' ? new AbortController() : null;
    var timeout = controller ? window.setTimeout(function () { controller.abort(); }, REQUEST_TIMEOUT) : null;
    var response;
    try {
      response = await fetch(endpoint(file), {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8' },
        body: new URLSearchParams(params).toString(),
        credentials: 'same-origin',
        signal: controller ? controller.signal : undefined
      });
    } catch (error) {
      if (error && error.name === 'AbortError') throw new Error('请求超时，请稍后重试');
      throw new Error('网络连接失败，请检查网络后重试');
    } finally {
      if (timeout) window.clearTimeout(timeout);
    }

    var text = await response.text();
    var payload = null;
    try {
      payload = text ? JSON.parse(text) : null;
    } catch (error) {
      if (response.ok) throw new Error('服务返回了无法识别的数据');
    }

    if (!response.ok) {
      var fallback = response.status === 429 ? '请求过于频繁，请稍后再试' : '请求失败（' + response.status + '）';
      throw new Error(readError(payload || text, fallback));
    }
    return payload;
  }

  function validateSingleForm() {
    var normalized = normalizeUrl(urlInput.value);
    urlInput.setAttribute('aria-invalid', normalized ? 'false' : 'true');
    if (!normalized) {
      announce('请输入有效的 http 或 https 网址', true);
      urlInput.focus();
      return null;
    }

    var custom = customInput.value.trim();
    var customValid = isValidCustomCode(custom);
    customInput.setAttribute('aria-invalid', customValid ? 'false' : 'true');
    if (!customValid) {
      announce('自定义短码需为 1–3 段、每段 3–16 位小写字母、数字、连字符或下划线，以字母或数字开头，且不能是系统保留路径', true);
      customInput.focus();
      return null;
    }

    urlInput.value = normalized;
    var domain = domainSelect.value || '';
    // #47：密码保护的建链能力 API 与文档里已有，前台也需提供入口。
    var password = passwordInput && typeof passwordInput.value === 'string' ? passwordInput.value : '';
    return { url: normalized, custom: custom, expire: expireSelect.value, domain: domain, password: password };
  }

  function getFocusableElements() {
    return Array.prototype.slice.call(dialog.querySelectorAll('a[href], button:not([disabled]), input:not([disabled]), [tabindex]:not([tabindex="-1"])'));
  }

  // 游客短链的下一步：未登录时展示「登录并保存」提示，登录后隐藏。
  function syncSaveHint() {
    if (!resultSaveHint) return;
    var show = !memberState.loggedIn;
    resultSaveHint.hidden = !show;
    if (show && resultSaveLink) {
      resultSaveLink.href = 'member/login?redirect=' + encodeURIComponent('./member/');
    }
  }

  function openDialog(shortUrl) {
    lastFocusedElement = document.activeElement;
    resultInput.value = shortUrl;
    previewButton.href = shortUrl;
    syncSaveHint();
    // 默认即渲染二维码（移动端扫码是核心诉求），省去一次点击
    qrBox.hidden = false;
    qrBox.replaceChildren();
    renderQr();
    qrButton.textContent = '隐藏二维码';
    qrButton.setAttribute('aria-expanded', 'true');
    if (qrDownloadButton) qrDownloadButton.hidden = false;
    dialogBackdrop.hidden = false;
    document.body.classList.add('dialog-open');
    // 焦点落在刚生成的短链输入框上（并选中），键盘用户一次 Tab 即可复制；
    // 关闭按钮仍在 tab 序列内，用 Esc / Shift+Tab 依然可达。
    if (resultInput && typeof resultInput.focus === 'function') {
      resultInput.focus();
      if (typeof resultInput.select === 'function') resultInput.select();
    } else {
      dialogClose.focus();
    }
  }

  function closeDialog() {
    if (dialogBackdrop.hidden) return;
    dialogBackdrop.hidden = true;
    document.body.classList.remove('dialog-open');
    qrBox.hidden = true;
    qrBox.replaceChildren();
    if (lastFocusedElement && typeof lastFocusedElement.focus === 'function') lastFocusedElement.focus();
  }

  async function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return;
    }
    var helper = document.createElement('textarea');
    helper.value = text;
    helper.setAttribute('readonly', '');
    helper.style.position = 'fixed';
    helper.style.opacity = '0';
    document.body.appendChild(helper);
    helper.select();
    var copied = document.execCommand('copy');
    helper.remove();
    if (!copied) throw new Error('copy failed');
  }

  function showQrFallback(url) {
    var message = document.createElement('p');
    message.className = 'qr-fallback';
    message.textContent = '二维码暂时无法生成。你仍可复制或直接访问短链接：' + url;
    qrBox.appendChild(message);
  }

  function renderQr() {
    qrBox.replaceChildren();
    try {
      if (typeof window.QRCode !== 'function') throw new Error('QRCode unavailable');
      new window.QRCode(qrBox, { text: resultInput.value, width: 180, height: 180 });
    } catch (error) {
      showQrFallback(resultInput.value);
    }
  }

  function normalizeBatchPayload(payload) {
    if (Array.isArray(payload)) return payload;
    if (!payload || typeof payload !== 'object') return [];
    if (Array.isArray(payload.data)) return payload.data;
    if (Array.isArray(payload.results)) return payload.results;
    if (payload.data && Array.isArray(payload.data.results)) return payload.data.results;
    return [];
  }

  // 与统计页 /stats.php 的 redactUrl() 行为对齐：隐藏 userinfo、query、fragment，
  // 避免把长链中的 access_token / 签名等敏感参数渲染到页面（会进入浏览器
  // tooltip、截图与分享）。
  function redactUrl(value) {
    var raw = String(value || '').trim();
    if (raw === '') return '';
    var parsed;
    try {
      parsed = new URL(raw);
    } catch (e) {
      return raw.length > 8 ? raw.slice(0, 8) + '…' : raw;
    }
    var out = parsed.origin + (parsed.pathname || '/');
    if (parsed.search) out += '?[已隐藏]';
    if (parsed.hash) out += '#[已隐藏]';
    return out;
  }

  function createBatchItem(item) {
    var row = document.createElement('li');
    var source = document.createElement('div');
    var output = document.createElement('div');
    var shortUrl = extractShortUrl(item);
    var success = isSuccess(item) && Boolean(shortUrl);

    row.className = 'result-item' + (success ? '' : ' is-error');
    source.className = 'result-source';
    // 只显示脱敏后的地址；不写 title，避免悬停时泄露完整长链。
    source.textContent = redactUrl(item.url || item.long_url || item.longUrl) || '网址';
    output.className = 'result-output';

    if (success) {
      var link = document.createElement('a');
      var copy = document.createElement('button');
      link.className = 'result-link';
      link.href = shortUrl;
      link.target = '_blank';
      link.rel = 'noopener noreferrer';
      link.textContent = shortUrl;
      link.title = shortUrl;
      copy.className = 'mini-copy';
      copy.type = 'button';
      copy.textContent = '复制';
      copy.dataset.copy = shortUrl;
      copy.setAttribute('aria-label', '复制短链接 ' + shortUrl);
      output.append(link, copy);
    } else {
      var error = document.createElement('span');
      error.className = 'result-error';
      error.textContent = readError(item, '生成失败');
      output.appendChild(error);
    }

    row.append(source, output);
    return { element: row, success: success, shortUrl: success ? shortUrl : '' };
  }

  function renderBatch(items) {
    // 不再截断到本地常量（#50）：服务端返回多少就渲染多少。此前的
    // items.slice(0, MAX_BATCH_ITEMS) 在服务端返回 300 条时只显 100 条，
    // 而汇总仍按 100 报告「100 成功 0 失败」，另外 200 条凭空消失。
    var fragment = document.createDocumentFragment();
    var successCount = 0;
    var created = [];
    batchList.replaceChildren();

    items.forEach(function (item) {
      var rendered = createBatchItem(item || {});
      if (rendered.success) {
        successCount += 1;
        created.push(rendered.shortUrl);
      }
      fragment.appendChild(rendered.element);
    });
    // 批量结果同样进最近生成（#52），否则一次批量后关掉结果区就再也没处找回。
    rememberShortUrls(created);

    batchList.appendChild(fragment);
    batchSummary.textContent = successCount + ' 条成功，' + (items.length - successCount) + ' 条失败';
    batchResults.hidden = false;
    var reduceMotion = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    batchResults.scrollIntoView({ behavior: reduceMotion ? 'auto' : 'smooth', block: 'nearest' });
  }

  function getBatchLines() {
    return batchInput.value.split(/\r?\n/).map(function (line) { return line.trim(); }).filter(Boolean);
  }

  function updateBatchCount() {
    var count = getBatchLines().length;
    batchCount.textContent = Math.min(count, MAX_BATCH_ITEMS) + ' / ' + MAX_BATCH_ITEMS;
    batchCount.style.color = count > MAX_BATCH_ITEMS ? 'var(--danger)' : '';
    batchInput.setAttribute('aria-invalid', count > MAX_BATCH_ITEMS ? 'true' : 'false');
  }

  singleForm.addEventListener('submit', async function (event) {
    event.preventDefault();
    var params = validateSingleForm();
    if (!params) return;

    setBusy(singleButton, true, '生成中…', '生成短链接');
    try {
      // 已登录时后端会校验 CSRF，这里随请求带上当前会话 token（匿名时为空）。
      var payload = await postForm('api.php', Object.assign({}, params, { csrf: memberState.csrf || '' }));
      if (!isSuccess(payload)) throw new Error(readError(payload, '短链接生成失败'));
      var shortUrl = extractShortUrl(payload);
      if (!shortUrl) throw new Error('服务未返回有效的短链接');
      rememberShortUrls([shortUrl]);
      rememberClaimToken(shortUrl, payload && payload.claim_token);
      openDialog(shortUrl);
    } catch (error) {
      announce(error.message || '短链接生成失败，请稍后重试', true);
    } finally {
      setBusy(singleButton, false, '生成中…', '生成短链接');
    }
  });

  batchForm.addEventListener('submit', async function (event) {
    event.preventDefault();
    if (!memberState.loggedIn) {
      // 输入内容先落 sessionStorage，登录回来自动回填，避免整页跳转丢失粘贴的列表
      saveBatchDraft();
      announce('批量生成需要登录，正在跳转…', true);
      window.location.href = 'member/login?redirect=' + encodeURIComponent(location.pathname + '#batch');
      return;
    }
    var lines = getBatchLines();
    if (!lines.length) {
      batchInput.setAttribute('aria-invalid', 'true');
      announce('请至少输入一个网址', true);
      batchInput.focus();
      return;
    }
    if (lines.length > MAX_BATCH_ITEMS) {
      batchInput.setAttribute('aria-invalid', 'true');
      announce('一次最多处理 ' + MAX_BATCH_ITEMS + ' 条网址，请删减后重试', true);
      batchInput.focus();
      return;
    }

    batchInput.setAttribute('aria-invalid', 'false');
    setBusy(batchButton, true, '生成中…', '批量生成');
    try {
      var payload = await postForm('batch.php', { urls: lines.join('\n'), domain: domainSelect.value || '', csrf: memberState.csrf || '' });
      var items = normalizeBatchPayload(payload);
      if (!items.length) throw new Error(readError(payload, '服务未返回批量结果'));
      renderBatch(items);
      announce('批量处理完成');
    } catch (error) {
      announce(error.message || '批量生成失败，请稍后重试', true);
    } finally {
      setBusy(batchButton, false, '生成中…', '批量生成');
    }
  });

  batchInput.addEventListener('input', function () {
    updateBatchCount();
    saveBatchDraft();
  });
  urlInput.addEventListener('input', function () { urlInput.removeAttribute('aria-invalid'); });
  customInput.addEventListener('input', function () {
    customInput.value = customInput.value.toLowerCase().replace(/[^a-z0-9_\/-]/g, '').slice(0, 50);
    customInput.removeAttribute('aria-invalid');
  });

  if (navToggle) {
    navToggle.addEventListener('click', function () {
      setNavOpen(!headerNav.classList.contains('is-open'));
    });
    // 点击菜单内链接后收起面板；点击面板外区域同样收起
    headerNav.addEventListener('click', function (event) {
      if (event.target.closest('a')) setNavOpen(false);
    });
    document.addEventListener('click', function (event) {
      if (!headerNav.classList.contains('is-open')) return;
      if (headerNav.contains(event.target) || navToggle.contains(event.target)) return;
      setNavOpen(false);
    });
  }

  // 二维码下载：canvas → PNG（本地生成，不依赖第三方服务）
  if (qrDownloadButton) {
    qrDownloadButton.addEventListener('click', function () {
      var canvas = qrBox.querySelector('canvas');
      if (!canvas) {
        var img = qrBox.querySelector('img');
        if (img) {
          var link = document.createElement('a');
          link.href = img.src;
          link.download = 'short-url-qrcode.png';
          link.click();
          return;
        }
        announce('二维码尚未生成，请稍后重试', true);
        return;
      }
      try {
        var a = document.createElement('a');
        a.href = canvas.toDataURL('image/png');
        a.download = 'short-url-qrcode.png';
        a.click();
        announce('二维码已下载');
      } catch (e) {
        announce('二维码下载失败，请长按图片保存', true);
      }
    });
  }

  dialogClose.addEventListener('click', closeDialog);
  dialogBackdrop.addEventListener('click', function (event) {
    if (event.target === dialogBackdrop) closeDialog();
  });

  dialogBackdrop.addEventListener('keydown', function (event) {
    if (event.key === 'Escape') {
      event.preventDefault();
      closeDialog();
      return;
    }
    if (event.key !== 'Tab') return;
    var focusable = getFocusableElements();
    if (!focusable.length) {
      event.preventDefault();
      dialog.focus();
      return;
    }
    var first = focusable[0];
    var last = focusable[focusable.length - 1];
    if (event.shiftKey && document.activeElement === first) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault();
      first.focus();
    }
  });

  copyButton.addEventListener('click', async function () {
    try {
      await copyText(resultInput.value);
      announce('短链接已复制');
      copyButton.textContent = '已复制';
      window.setTimeout(function () { copyButton.textContent = '复制'; }, 1600);
    } catch (error) {
      resultInput.focus();
      resultInput.select();
      announce('自动复制失败，已选中链接，请手动复制', true);
    }
  });

  qrButton.addEventListener('click', function () {
    var willShow = qrBox.hidden;
    if (willShow && !qrBox.childNodes.length) renderQr();
    qrBox.hidden = !willShow;
    qrButton.textContent = willShow ? '隐藏二维码' : '显示二维码';
    qrButton.setAttribute('aria-expanded', willShow ? 'true' : 'false');
  });

  // 「再生成一条」：关闭弹窗、清空并聚焦输入框，支持连续高频生成
  againButton.addEventListener('click', function () {
    closeDialog();
    urlInput.value = '';
    urlInput.removeAttribute('aria-invalid');
    urlInput.focus();
  });

  batchList.addEventListener('click', async function (event) {
    var button = event.target.closest('[data-copy]');
    if (!button || !batchList.contains(button)) return;
    try {
      await copyText(button.dataset.copy);
      announce('短链接已复制');
      button.textContent = '已复制';
      window.setTimeout(function () { button.textContent = '复制'; }, 1400);
    } catch (error) {
      announce('复制失败，请打开链接后手动复制', true);
    }
  });

  // ---------------- 会员登录 / 注册 ----------------

  function setMemberUI(member) {
    memberState.loggedIn = Boolean(member);
    if (member) {
      memberLoginBtn.hidden = true;
      memberLogoutBtn.hidden = false;
      memberUser.hidden = false;
      memberUser.textContent = (member.username || member.email || '') + ' ›';
    } else {
      memberLoginBtn.hidden = false;
      memberLogoutBtn.hidden = true;
      memberUser.hidden = true;
      memberUser.textContent = '';
    }
    // 域名池仅登录会员可选：服务端会忽略匿名的 domain 参数，若对匿名访客
    // 展示下拉框，选了也不生效，是摆设控件。登录后加载，登出即隐藏。
    if (memberState.loggedIn) {
      loadDomains();
    } else if (domainField && !domainField.hidden) {
      domainField.hidden = true;
      domainSelect.value = '';
    }
    setBatchGate();
    syncSaveHint();
  }

  // 批量区未登录时的引导态：直接显示「登录后可用」而不是等提交才整页跳走，
  // 用户已粘贴的内容用 sessionStorage 暂存，登录回来可自动回填。
  function setBatchGate() {
    if (!batchGate) return;
    var gated = !memberState.loggedIn;
    batchGate.hidden = !gated;
    if (batchInput) batchInput.setAttribute('aria-describedby', gated ? 'batch-help batch-gate' : 'batch-help');
    if (batchButton) {
      batchButton.dataset.gated = gated ? '1' : '';
      batchButton.title = gated ? '批量生成需要登录' : '';
    }
  }

  // 「仅注册使用」开关开启时，匿名访客的建链表单切换为登录引导
  // （服务端 /api.php 同步 401 兜底，这里只是体验层前置）。
  function setSingleGate() {
    if (!singleGate || !singleForm) return;
    var gated = memberState.requireReg && !memberState.loggedIn;
    singleGate.hidden = !gated;
    singleForm.hidden = gated;
    if (singleButton) singleButton.disabled = gated;
  }

  var BATCH_DRAFT_KEY = 'dwz:batch-draft';

  function saveBatchDraft() {
    if (!batchInput) return;
    try {
      if (batchInput.value.trim() === '') window.sessionStorage.removeItem(BATCH_DRAFT_KEY);
      else window.sessionStorage.setItem(BATCH_DRAFT_KEY, batchInput.value);
    } catch (e) { /* 隐私模式下不可用，忽略 */ }
  }

  function restoreBatchDraft() {
    if (!batchInput) return;
    try {
      var draft = window.sessionStorage.getItem(BATCH_DRAFT_KEY);
      if (draft && batchInput.value === '') {
        batchInput.value = draft;
        updateBatchCount();
      }
    } catch (e) { /* 忽略 */ }
  }

  // 移动端折叠菜单（会员入口在移动端唯一可达路径）
  function setNavOpen(open) {
    if (!headerNav || !navToggle) return;
    headerNav.classList.toggle('is-open', open);
    navToggle.setAttribute('aria-expanded', open ? 'true' : 'false');
    navToggle.setAttribute('aria-label', open ? '收起导航菜单' : '展开导航菜单');
  }

  // 获取当前登录态 + CSRF token（用于批量接口）
  // 最近生成（#52）：「复制前手滑把弹窗关了」此前没有任何找回手段——生成结果只存在
  // 于弹窗里，关掉即永久丢失。落在本机 localStorage，上限 5 条、新的在前。
  var RECENT_KEY = 'dwz_recent_links';
  // 认领令牌：游客建链时服务端返回一次性 claim_token，只保存在创建它的浏览器里。
  // 会员中心认领时必须随 uid 一起提交，公开短码本身不再足以认领（防短链劫持）。
  var CLAIM_TOKENS_KEY = 'dwz_claim_tokens';
  var RECENT_MAX = 5;
  var recentPanel = document.getElementById('recentPanel');
  var recentList = document.getElementById('recentList');
  var clearRecentButton = document.getElementById('clearRecent');

  function rememberClaimToken(shortUrl, token) {
    if (typeof token !== 'string' || !/^[a-f0-9]{32,128}$/.test(token)) return;
    try {
      var pathname = new URL(shortUrl, document.baseURI).pathname.replace(/\/+$/, '');
      var uid = pathname.split('/').pop() || '';
      if (!CUSTOM_CODE_PATTERN.test(uid)) return;
      var raw = window.localStorage.getItem(CLAIM_TOKENS_KEY);
      var map = raw ? JSON.parse(raw) : {};
      if (!map || typeof map !== 'object' || Array.isArray(map)) map = {};
      map[uid] = token;
      var keys = Object.keys(map);
      if (keys.length > 20) {
        keys.slice(0, keys.length - 20).forEach(function (k) { delete map[k]; });
      }
      window.localStorage.setItem(CLAIM_TOKENS_KEY, JSON.stringify(map));
    } catch (e) {
      // 隐私模式或配额满时静默降级；认领横幅不会出现，但建链主流程不受影响。
    }
  }

  function readRecent() {
    try {
      var raw = window.localStorage.getItem(RECENT_KEY);
      var parsed = raw ? JSON.parse(raw) : [];
      return Array.isArray(parsed) ? parsed.filter(function (u) { return typeof u === 'string' && /^https?:\/\//.test(u); }) : [];
    } catch (e) {
      // 隐私模式或配额满时 localStorage 会抛错：静默降级，绝不让主流程失败。
      return [];
    }
  }

  function renderRecent() {
    if (!recentPanel || !recentList) return;
    var items = readRecent();
    recentPanel.hidden = items.length === 0;
    recentList.replaceChildren();
    items.forEach(function (url) {
      var li = document.createElement('li');
      li.className = 'recent-item';
      var link = document.createElement('a');
      link.href = url;
      link.className = 'mono';
      link.textContent = url;
      link.target = '_blank';
      link.rel = 'noopener';
      var copy = document.createElement('button');
      copy.type = 'button';
      copy.className = 'button button-secondary button-sm';
      copy.textContent = '复制';
      copy.addEventListener('click', async function () {
        try {
          await copyText(url);
          announce('已复制 ' + url);
        } catch (e) {
          announce('复制失败，请手动选择', true);
        }
      });
      li.append(link, copy);
      recentList.append(li);
    });
  }

  function rememberShortUrls(urls) {
    var clean = (urls || []).filter(function (u) { return typeof u === 'string' && u.indexOf('http') === 0; });
    if (!clean.length) return;
    try {
      var next = clean.concat(readRecent()).filter(function (u, i, arr) { return arr.indexOf(u) === i; }).slice(0, RECENT_MAX);
      window.localStorage.setItem(RECENT_KEY, JSON.stringify(next));
    } catch (e) {
      return;
    }
    renderRecent();
  }

  if (clearRecentButton) {
    clearRecentButton.addEventListener('click', function () {
      try {
        window.localStorage.removeItem(RECENT_KEY);
        window.localStorage.removeItem(CLAIM_TOKENS_KEY);
      } catch (e) { /* 隐私模式忽略 */ }
      renderRecent();
      announce('已清空本机最近生成记录');
    });
  }

  async function loadMemberState() {
    try {
      var response = await fetch(endpoint('member.php'), {
        method: 'POST',
        credentials: 'same-origin'
      });
      var payload = await response.json();
      if (payload && payload.result === 1 && payload.data) {
        memberState.csrf = payload.data.csrf || '';
        memberState.requireReg = Boolean(payload.data.require_registration);
        // #50：管理员可调的批量上限走会话下发，不再依赖本地写死的 100。
        // 只接受 1–1000 的整数，越界就保持默认——避免配置写错把界面挡死。
        var serverBatchMax = Number(payload.data.batch_max);
        if (Number.isInteger(serverBatchMax) && serverBatchMax >= 1 && serverBatchMax <= 1000) {
          MAX_BATCH_ITEMS = serverBatchMax;
        }
        updateBatchCount();
        setMemberUI(payload.data.member);
      } else {
        setMemberUI(null);
      }
    } catch (e) {
      setMemberUI(null);
    } finally {
      setBatchGate();
      setSingleGate();
    }
  }

  // 登出后跳转到会员中心登录页（登录/注册统一收敛到 /member/login）
  async function handleLogout() {
    try {
      var body = new URLSearchParams();
      body.set('action', 'logout');
      body.set('csrf', memberState.csrf || '');
      await fetch(endpoint('member.php'), {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8' },
        body: body.toString(),
        credentials: 'same-origin'
      });
    } catch (e) { /* 忽略 */ }
    window.location.href = 'member/login';
  }

  memberLogoutBtn.addEventListener('click', function (event) { event.preventDefault(); handleLogout(); });

  // 每个 fetch 的 POST 请求都带上会话 cookie（确保批量接口能识别登录态）
  updateBatchCount();

  // Load available domains for the domain selector（仅登录会员；幂等，避免重复 append）
  async function loadDomains() {
    if (domainsLoaded) {
      domainField.hidden = false;
      return;
    }
    try {
      var response = await fetch(endpoint('admin/api/domains/active'), {
        method: 'GET',
        credentials: 'same-origin',
        signal: AbortSignal.timeout ? AbortSignal.timeout(5000) : undefined
      });
      if (!response.ok) {
        // 非 Docker 部署若未配置 /admin/api 反代，这里会 404：
        // 显式告知而不是静默隐藏下拉框，避免「域名池选不中」无任何反馈。
        announce('域名列表加载失败（将使用默认域名）', true);
        return;
      }
      var domains = await response.json();
      var list = Array.isArray(domains) ? domains : (domains && domains.data ? domains.data : []);
      if (!list.length) return;
      list.forEach(function (d) {
        var opt = document.createElement('option');
        opt.value = d.id;
        opt.textContent = (d.scheme || 'https') + '://' + d.domain;
        if (d.name) opt.textContent += ' (' + d.name + ')';
        domainSelect.appendChild(opt);
      });
      domainsLoaded = true;
      domainField.hidden = false;
      domainField.classList.add('fade-in');
    } catch (e) {
      // 网络异常同样显式提示：多域名用户需要知道短链会落到默认域名
      announce('域名列表加载失败（将使用默认域名）', true);
    }
  }

  // 真实在线状态：请求 /health。三种结果必须分开——把「没装 Go 后端」报成
  // 「维护中」是纯 PHP 部署下最常见的自我拆台：站点完全健康，页头却永远红着
  // （#51）。.htaccess 与 nginx.example.conf 都支持不含后端的形态，且它们对
  // /health 返回的正是 502/404。
  function checkHealth() {
    var note = document.querySelector('.header-note');
    if (!note) return;
    // 用显式 .status-label 定位，取代依赖「最后一个是文本节点」的脆弱契约
    var label = note.querySelector('.status-label');
    function setState(state, text) {
      note.classList.toggle('is-down', state === 'down');
      note.dataset.state = state;
      // 未部署后端时整块隐藏：灯不亮不代表服务有问题，藏起来比误报更诚实。
      note.hidden = state === 'unknown';
      if (label) label.textContent = text;
    }
    fetch('./health', { method: 'GET', cache: 'no-store' })
      .then(function (r) {
        if (r.ok) return setState('up', '在线');
        if (r.status === 502 || r.status === 404) return setState('unknown', '');
        return setState('down', '维护中');
      })
      .catch(function () { setState('down', '维护中'); });
  }

  // Cookie 告知横幅：未记忆过选择时显示；同意写入 localStorage。
  // 仅使用必要会话 Cookie，无第三方追踪，故采用告知条而非阻断式同意墙。
  function initCookieBanner() {
    var banner = document.getElementById('cookie-banner');
    var accept = document.getElementById('cookie-accept');
    if (!banner || !accept) return;
    var KEY = 'dwz:cookie-notice-accepted';
    try {
      if (localStorage.getItem(KEY)) return;
    } catch (e) { return; }
    banner.hidden = false;
    accept.addEventListener('click', function () {
      try { localStorage.setItem(KEY, '1'); } catch (e) { /* 隐私模式下忽略 */ }
      banner.hidden = true;
    });
  }

  // 自托管 Core Web Vitals 采集：LCP/CLS/INP/TTFB 聚合后在页面隐藏时
  // 用 sendBeacon 上报 /rum.php（只含性能数值与路径，不含 Cookie 与页面内容）。
  function initWebVitals() {
    if (!('PerformanceObserver' in window) || !navigator.sendBeacon) return;
    var vitals = { lcp: 0, cls: 0, inp: 0, ttfb: 0 };
    var sent = false;
    try {
      new PerformanceObserver(function (list) {
        var es = list.getEntries();
        if (es.length) vitals.lcp = es[es.length - 1].startTime;
      }).observe({ type: 'largest-contentful-paint', buffered: true });
      new PerformanceObserver(function (list) {
        list.getEntries().forEach(function (e) {
          if (!e.hadRecentInput) vitals.cls += e.value;
        });
      }).observe({ type: 'layout-shift', buffered: true });
      new PerformanceObserver(function (list) {
        list.getEntries().forEach(function (e) {
          if (e.duration > vitals.inp) vitals.inp = e.duration;
        });
      }).observe({ type: 'event', buffered: true, durationThreshold: 40 });
      var nav = performance.getEntriesByType('navigation')[0];
      if (nav) vitals.ttfb = nav.responseStart;
    } catch (e) { return; }
    function send() {
      if (sent) return;
      sent = true;
      try {
        navigator.sendBeacon('./rum.php', new Blob([JSON.stringify({
          m: 'cwv',
          lcp: vitals.lcp,
          cls: vitals.cls,
          inp: vitals.inp,
          ttfb: vitals.ttfb,
          url: location.pathname
        })], { type: 'application/json' }));
      } catch (e) { /* 忽略上报失败 */ }
    }
    document.addEventListener('visibilitychange', function () {
      if (document.visibilityState === 'hidden') send();
    });
    window.addEventListener('pagehide', send);
  }

  restoreBatchDraft();
  setBatchGate();
  initCookieBanner();
  initWebVitals();
  // 域名下拉改由登录态驱动：loadMemberState → setMemberUI → loadDomains()
  loadMemberState();
  renderRecent();
  checkHealth();
  window.setInterval(checkHealth, 60000);
}());
