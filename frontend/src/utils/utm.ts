// UTM 构建器工具（v1.19）：把常见的五个 utm_* 参数合并进目标地址（已有同名参数
// 会被新值覆盖），用于活动投放前的快速打标。纯函数，便于单测。
export interface UTMFields {
  source?: string
  medium?: string
  campaign?: string
  term?: string
  content?: string
}

const UTM_KEYS: [string, keyof UTMFields][] = [
  ['utm_source', 'source'],
  ['utm_medium', 'medium'],
  ['utm_campaign', 'campaign'],
  ['utm_term', 'term'],
  ['utm_content', 'content']
]

export function buildUTMUrl(rawUrl: string, fields: UTMFields): string {
  const trimmed = (rawUrl ?? '').trim()
  if (!trimmed) throw new Error('请先填写目标 URL')
  let parsed: URL
  try {
    parsed = new URL(trimmed)
  } catch {
    throw new Error('目标 URL 格式不正确')
  }
  if (!['http:', 'https:'].includes(parsed.protocol)) {
    throw new Error('仅支持 http / https 链接')
  }
  for (const [key, field] of UTM_KEYS) {
    const value = (fields[field] ?? '').trim()
    if (value) parsed.searchParams.set(key, value)
  }
  return parsed.toString()
}
