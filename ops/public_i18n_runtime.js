/* DWZ ShortURL public front-end i18n runtime (v1.20).
 * Generated into assets/public-i18n.js by ops/build_public_i18n.mjs together with
 * the dictionary from frontend/src/i18n/public-en.json. Do not edit the built
 * assets file by hand.
 *
 * Behaviour: zh-CN is the zero-cost default (no DOM work). When the visitor has
 * stored en-US in localStorage/cookie dwz_locale, text nodes, common attributes,
 * <title>, meta description / Open Graph tags and dynamically inserted DOM are
 * translated via exact dictionary lookups. A floating language switch is
 * injected bottom-right; switching stores the preference and reloads the page.
 */
(function () {
  var DICT = __DWZ_PUBLIC_DICT__;
  var KEY = 'dwz_locale';
  var SKIP = 'script, style, noscript, code, pre, textarea, [data-no-i18n], [contenteditable="true"]';
  // Textarea contents must stay untouched, but its placeholder is UI copy.
  var ATTR_SKIP = 'script, style, noscript, code, pre, [data-no-i18n], [contenteditable="true"]';
  var ATTRS = ['placeholder', 'title', 'aria-label', 'alt'];
  var META_SELECTOR = 'meta[name="description"], meta[property="og:title"], meta[property="og:description"], meta[property="og:image:alt"], meta[name="twitter:title"], meta[name="twitter:description"]';

  function readStoredLocale() {
    try {
      var v = localStorage.getItem(KEY);
      if (v === 'en-US' || v === 'zh-CN') return v;
    } catch (e) { /* storage blocked */ }
    var m = null;
    try { m = String(document.cookie || '').match(/(?:^|;\s*)dwz_locale=(en-US|zh-CN)/); } catch (e) { m = null; }
    if (m) return m[1];
    return null;
  }

  // Pages declare their natural language via <html lang>. Without a stored
  // preference the page language wins (so api.en.html stays English instead of
  // being "translated" by a zh -> en dictionary).
  var pageLang = String((document.documentElement && document.documentElement.lang) || '').toLowerCase().indexOf('en') === 0 ? 'en-US' : 'zh-CN';
  var stored = readStoredLocale();
  var locale = stored || pageLang;

  // Fully translated companion pages (api.html <-> api.en.html) declare each
  // other with <link rel="alternate" hreflang>. When switching language, go to
  // the companion page instead of dictionary-translating DOM text nodes.
  function alternateFor(target) {
    var links = document.querySelectorAll('link[rel="alternate"][hreflang]');
    for (var i = 0; i < links.length; i++) {
      var hl = String(links[i].getAttribute('hreflang') || '').toLowerCase();
      var hit = target === 'en-US' ? (hl === 'en' || hl.indexOf('en-') === 0) : (hl === 'zh' || hl.indexOf('zh-') === 0);
      if (hit) return links[i].getAttribute('href');
    }
    return null;
  }

  function storeLocale(next) {
    try { localStorage.setItem(KEY, next); } catch (e) { /* ignore */ }
    try { document.cookie = KEY + '=' + next + ';path=/;max-age=31536000;SameSite=Lax'; } catch (e) { /* ignore */ }
  }

  function lookup(raw) {
    if (!raw) return null;
    var trimmed = String(raw).trim();
    if (!trimmed) return null;
    if (!Object.prototype.hasOwnProperty.call(DICT, trimmed)) return null;
    var hit = DICT[trimmed];
    var idx = raw.indexOf(trimmed);
    if (idx < 0) return hit;
    return raw.slice(0, idx) + hit + raw.slice(idx + trimmed.length);
  }

  function translateAttrs(root) {
    if (!root || root.nodeType !== 1) return;
    var els = [root];
    if (root.querySelectorAll) {
      var nodes = root.querySelectorAll('*');
      for (var i = 0; i < nodes.length; i++) els.push(nodes[i]);
    }
    for (var j = 0; j < els.length; j++) {
      var el = els[j];
      if (el.closest && el.closest(ATTR_SKIP)) continue;
      for (var k = 0; k < ATTRS.length; k++) {
        var a = ATTRS[k];
        var val = el.getAttribute(a);
        if (val) {
          var tv = lookup(val);
          if (tv && tv !== val) el.setAttribute(a, tv);
        }
      }
    }
  }

  function translateNode(node) {
    if (locale !== 'en-US' || !node) return;
    if (node.nodeType === 3) {
      var p = node.parentNode;
      if (p && p.nodeType === 1 && p.matches && p.matches(SKIP)) return;
      var raw = node.nodeValue || '';
      var tr = lookup(raw);
      if (tr && tr !== raw) node.nodeValue = tr;
      return;
    }
    if (node.nodeType !== 1) return;
    var el = node;
    translateAttrs(el);
    if (el.matches && el.matches(SKIP)) return;
    if (!document.createTreeWalker) return;
    var walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    var cur;
    while ((cur = walker.nextNode())) {
      var pp = cur.parentNode;
      if (pp && pp.nodeType === 1 && pp.matches && pp.matches(SKIP)) continue;
      var text = cur.nodeValue || '';
      var translated = lookup(text);
      if (translated && translated !== text) cur.nodeValue = translated;
    }
  }

  function translateHead() {
    var title = document.querySelector('title');
    if (title) {
      var rawTitle = title.textContent || '';
      var tt = lookup(rawTitle);
      if (tt && tt !== rawTitle) title.textContent = tt;
    }
    var metas = document.querySelectorAll(META_SELECTOR);
    for (var i = 0; i < metas.length; i++) {
      var c = metas[i].getAttribute('content') || '';
      var mc = lookup(c);
      if (mc && mc !== c) metas[i].setAttribute('content', mc);
    }
    var og = document.querySelector('meta[property="og:locale"]');
    if (og) og.setAttribute('content', 'en_US');
  }

  function translateNow() {
    if (locale !== 'en-US' || pageLang === 'en-US' || !document.body) return;
    document.documentElement.lang = 'en';
    translateHead();
    translateNode(document.body);
    if (window.MutationObserver && !window.__dwzPublicI18nObs) {
      window.__dwzPublicI18nObs = new MutationObserver(function (mutations) {
        for (var i = 0; i < mutations.length; i++) {
          var m = mutations[i];
          if (m.type === 'characterData') {
            var parent = m.target.parentNode;
            if (!(parent && parent.nodeType === 1 && parent.matches && parent.matches(SKIP))) {
              var raw = m.target.nodeValue || '';
              var tr = lookup(raw);
              if (tr && tr !== raw) m.target.nodeValue = tr;
            }
          } else if (m.type === 'childList') {
            for (var j = 0; j < m.addedNodes.length; j++) translateNode(m.addedNodes[j]);
          }
        }
      });
      window.__dwzPublicI18nObs.observe(document.body, { childList: true, subtree: true, characterData: true });
    }
  }

  function updateSwitch() {
    var b = document.getElementById('dwz-lang-switch');
    if (!b) return;
    b.textContent = locale === 'en-US' ? '中文' : 'English';
    // Use title (not aria-label): the accessible name falls back to the visible
    // text, satisfying axe label-content-name-mismatch and staying bilingual.
    b.title = locale === 'en-US' ? 'Switch to Chinese' : 'Switch to English';
  }

  function createSwitch() {
    if (!document.body || document.getElementById('dwz-lang-switch')) return;
    var b = document.createElement('button');
    b.id = 'dwz-lang-switch';
    b.type = 'button';
    b.setAttribute('data-no-i18n', '1');
    // CSSOM style assignment (not a markup style attribute): works under the
    // strict style-src CSP used by the public pages.
    b.style.position = 'fixed';
    b.style.right = '16px';
    b.style.bottom = '16px';
    b.style.zIndex = '2147483000';
    b.style.padding = '8px 14px';
    b.style.borderRadius = '999px';
    b.style.border = '1px solid rgba(15, 23, 42, 0.18)';
    b.style.background = '#ffffff';
    b.style.color = '#0f172a';
    b.style.font = '600 12px/1 -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif';
    b.style.cursor = 'pointer';
    b.style.boxShadow = '0 6px 20px rgba(15, 23, 42, 0.14)';
    b.addEventListener('click', function () {
      var next = locale === 'en-US' ? 'zh-CN' : 'en-US';
      storeLocale(next);
      var alt = next !== pageLang ? alternateFor(next) : null;
      if (alt) {
        window.location.href = alt;
        return;
      }
      window.location.reload();
    });
    document.body.appendChild(b);
    updateSwitch();
  }

  function boot() {
    // A stored preference for a different language redirects to the fully
    // translated companion page when the current page declares one.
    if (stored && stored !== pageLang) {
      var companion = alternateFor(stored);
      if (companion && companion !== window.location.pathname) {
        window.location.replace(companion);
        return;
      }
    }
    translateNow();
    createSwitch();
  }

  window.DwzPublicI18n = {
    locale: locale,
    pageLang: pageLang,
    lookup: lookup,
    translateNode: translateNode,
    translateNow: translateNow,
    setLocale: function (next) {
      if (next !== 'en-US' && next !== 'zh-CN') return;
      storeLocale(next);
      window.location.reload();
    }
  };

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
})();
