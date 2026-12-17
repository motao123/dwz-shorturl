/**
 * 批量二维码导出的参数约束，必须与后端 pkg.QRCodeStyle 保持一致。
 *
 * 这里抽出纯函数是为了让前端能在发起请求前就拦住非法参数（也便于单测），
 * 但真正的权威校验在后端 —— 前端任何一处校验被绕过都不影响安全边界。
 */
export const QR_MIN_SIZE = 128
export const QR_MAX_SIZE = 1024
export const QR_MAX_MARGIN = 10
export const QR_MAX_BATCH = 50
export const QR_MAX_LOGO_BYTES = 256 * 1024

export type QRLevel = 'L' | 'M' | 'Q' | 'H'

export interface QRCodeStyleInput {
  size?: number
  margin?: number
  foreground?: string
  background?: string
  level?: string
  /** Logo 必须是 data URL 或裸 base64；不接受远程地址 */
  logo?: string
}

const HEX_COLOR = /^#[0-9a-fA-F]{6}$/

/** 校验样式；返回错误文案数组（空数组表示通过） */
export function validateQRCodeStyle(input: QRCodeStyleInput): string[] {
  const errors: string[] = []
  if (input.size !== undefined) {
    if (!Number.isInteger(input.size) || input.size < QR_MIN_SIZE || input.size > QR_MAX_SIZE) {
      errors.push(`尺寸需为 ${QR_MIN_SIZE}-${QR_MAX_SIZE} 之间的整数`)
    }
  }
  if (input.margin !== undefined) {
    if (!Number.isInteger(input.margin) || input.margin < 0 || input.margin > QR_MAX_MARGIN) {
      errors.push(`边距需为 0-${QR_MAX_MARGIN} 之间的整数`)
    }
  }
  if (input.foreground !== undefined && !HEX_COLOR.test(input.foreground)) {
    errors.push('前景色必须是 #RRGGBB')
  }
  if (input.background !== undefined && !HEX_COLOR.test(input.background)) {
    errors.push('背景色必须是 #RRGGBB')
  }
  if (
    input.foreground &&
    input.background &&
    HEX_COLOR.test(input.foreground) &&
    HEX_COLOR.test(input.background) &&
    input.foreground.toLowerCase() === input.background.toLowerCase()
  ) {
    errors.push('前景色与背景色不能相同')
  }
  if (input.level !== undefined && !['L', 'M', 'Q', 'H'].includes(input.level.toUpperCase())) {
    errors.push('纠错级别只能是 L / M / Q / H')
  }
  if (input.logo !== undefined && input.logo !== '') {
    const logo = input.logo.trim()
    if (/^(https?:)?\/\//i.test(logo)) {
      errors.push('不接受远程 Logo 地址，请直接上传图片')
    } else if (!/^data:image\/(png|jpeg|gif);base64,/i.test(logo) && !/^[A-Za-z0-9+/=]+$/.test(logo)) {
      errors.push('Logo 必须是 PNG/JPEG/GIF 的 data URL 或 base64')
    }
  }
  return errors
}

/** 校验勾选数量；超限时返回错误文案，否则 null */
export function validateQRBatchCount(count: number, max = QR_MAX_BATCH): string | null {
  if (!Number.isInteger(count) || count <= 0) return '请先勾选要导出的短链'
  if (count > max) return `单次最多导出 ${max} 条，请减少勾选数量`
  return null
}
