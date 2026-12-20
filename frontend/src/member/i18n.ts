// Member console runtime i18n (v1.20). Reuses the shared public English
// dictionary (frontend/src/i18n/public-en.json) and mirrors the admin runtime
// DOM translator: zh-CN is zero-cost, en-US translates text nodes, common
// attributes and dynamically rendered DOM via exact dictionary lookups.
import PUBLIC_EN from '@/i18n/public-en.json'

export type MemberLocale = 'zh-CN' | 'en-US'

const LOCALE_KEY = 'dwz_locale'
const DICT = PUBLIC_EN as Record<string, string>
const SKIP_SELECTOR = 'script, style, noscript, code, pre, textarea, [data-no-i18n], [contenteditable="true"]'
const TRANSLATE_ATTRS = ['placeholder', 'title', 'aria-label', 'alt'] as const

export function readMemberLocale(): MemberLocale {
  try {
    const raw = localStorage.getItem(LOCALE_KEY)
    if (raw === 'en-US' || raw === 'zh-CN') return raw
  } catch {
    /* storage blocked */
  }
  try {
    const m = document.cookie.match(/(?:^|;\s*)dwz_locale=(en-US|zh-CN)/)
    if (m) return m[1] as MemberLocale
  } catch {
    /* cookie blocked */
  }
  return 'zh-CN'
}

export function isEnglish(): boolean {
  return readMemberLocale() === 'en-US'
}

export function setMemberLocale(next: MemberLocale): void {
  try {
    localStorage.setItem(LOCALE_KEY, next)
  } catch {
    /* ignore */
  }
  try {
    document.cookie = `${LOCALE_KEY}=${next};path=/;max-age=31536000;SameSite=Lax`
  } catch {
    /* ignore */
  }
  window.location.reload()
}

export function toggleMemberLocale(): void {
  setMemberLocale(isEnglish() ? 'zh-CN' : 'en-US')
}

export function translateMemberText(raw: string): string {
  if (readMemberLocale() !== 'en-US' || !raw) return raw
  const trimmed = raw.trim()
  if (!trimmed) return raw
  const hit = DICT[trimmed]
  if (!hit) return raw
  const idx = raw.indexOf(trimmed)
  return idx < 0 ? hit : raw.slice(0, idx) + hit + raw.slice(idx + trimmed.length)
}

function lookup(raw: string): string | null {
  if (!raw) return null
  const trimmed = raw.trim()
  if (!trimmed) return null
  const hit = DICT[trimmed]
  if (!hit) return null
  const idx = raw.indexOf(trimmed)
  return idx < 0 ? hit : raw.slice(0, idx) + hit + raw.slice(idx + trimmed.length)
}

export function translateMemberNode(node: Node): void {
  if (readMemberLocale() !== 'en-US') return
  if (node.nodeType === Node.TEXT_NODE) {
    const parent = node.parentNode as Element | null
    if (parent && parent.nodeType === Node.ELEMENT_NODE && parent.matches(SKIP_SELECTOR)) return
    const text = node.nodeValue || ''
    const tr = lookup(text)
    if (tr && tr !== text) node.nodeValue = tr
    return
  }
  if (node.nodeType !== Node.ELEMENT_NODE) return
  const el = node as Element
  if (el.matches(SKIP_SELECTOR)) return
  for (const attr of TRANSLATE_ATTRS) {
    const value = el.getAttribute(attr)
    if (value) {
      const tr = lookup(value)
      if (tr && tr !== value) el.setAttribute(attr, tr)
    }
  }
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT)
  let current: Node | null
  while ((current = walker.nextNode())) {
    const parent = current.parentNode as Element | null
    if (parent && parent.nodeType === Node.ELEMENT_NODE && parent.matches(SKIP_SELECTOR)) continue
    const text = current.nodeValue || ''
    const tr = lookup(text)
    if (tr && tr !== text) current.nodeValue = tr
  }
}

let observer: MutationObserver | null = null
let pending = new Set<Node>()
let scheduled = false

function flush(): void {
  scheduled = false
  const nodes = pending
  pending = new Set()
  nodes.forEach((n) => {
    if (n.isConnected) translateMemberNode(n)
  })
}

export function installMemberTranslator(): void {
  if (readMemberLocale() !== 'en-US' || typeof document === 'undefined' || !document.body) return
  document.documentElement.lang = 'en'
  translateMemberNode(document.body)
  if (observer) return
  observer = new MutationObserver((mutations) => {
    for (const m of mutations) {
      if (m.type === 'characterData') pending.add(m.target)
      else if (m.type === 'childList') m.addedNodes.forEach((n) => pending.add(n))
    }
    if (!pending.size) return
    if (!scheduled) {
      scheduled = true
      queueMicrotask(flush)
    }
  })
  observer.observe(document.body, { childList: true, subtree: true, characterData: true })
}

// Test-only helpers
export function resetMemberTranslatorForTest(): void {
  observer?.disconnect()
  observer = null
  pending = new Set()
  scheduled = false
}

export function dictionarySize(): number {
  return Object.keys(DICT).length
}
