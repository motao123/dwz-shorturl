import { describe, expect, it } from 'vitest'
import {
  QR_MAX_BATCH,
  QR_MAX_SIZE,
  QR_MIN_SIZE,
  validateQRBatchCount,
  validateQRCodeStyle
} from '../qrCode'

// 这些约束与后端 pkg.QRCodeStyle 一致：前端先拦是为了少一次往返，
// 真正的边界仍在后端（见 backend/internal/pkg/qrcode.go）。
describe('validateQRCodeStyle', () => {
  it('合法样式不报错', () => {
    expect(
      validateQRCodeStyle({
        size: 512,
        margin: 4,
        foreground: '#112233',
        background: '#ffffff',
        level: 'H'
      })
    ).toEqual([])
  })

  it('尺寸越界被拒', () => {
    expect(validateQRCodeStyle({ size: QR_MIN_SIZE - 1 }).length).toBe(1)
    expect(validateQRCodeStyle({ size: QR_MAX_SIZE + 1 }).length).toBe(1)
    expect(validateQRCodeStyle({ size: 320.5 }).length).toBe(1)
    expect(validateQRCodeStyle({ size: QR_MAX_SIZE })).toEqual([])
  })

  it('边距越界被拒', () => {
    expect(validateQRCodeStyle({ margin: -1 }).length).toBe(1)
    expect(validateQRCodeStyle({ margin: 11 }).length).toBe(1)
    expect(validateQRCodeStyle({ margin: 0 })).toEqual([])
  })

  it('颜色格式与前背景同色被拒', () => {
    expect(validateQRCodeStyle({ foreground: 'green' }).length).toBe(1)
    expect(validateQRCodeStyle({ foreground: '#fff' }).length).toBe(1)
    expect(validateQRCodeStyle({ foreground: '#FFFFFF', background: '#ffffff' }).length).toBe(1)
  })

  it('纠错级别只接受 L/M/Q/H', () => {
    expect(validateQRCodeStyle({ level: 'Z' }).length).toBe(1)
    expect(validateQRCodeStyle({ level: 'q' })).toEqual([])
  })

  it('拒绝远程 Logo 地址（防 SSRF）', () => {
    expect(validateQRCodeStyle({ logo: 'https://evil.example/logo.png' }).length).toBe(1)
    expect(validateQRCodeStyle({ logo: '//evil.example/logo.png' }).length).toBe(1)
    expect(validateQRCodeStyle({ logo: 'data:image/svg+xml;base64,PHN2Zz4=' }).length).toBe(1)
    expect(validateQRCodeStyle({ logo: 'data:image/png;base64,AAAA' })).toEqual([])
    expect(validateQRCodeStyle({ logo: 'iVBORw0KGgo=' })).toEqual([])
  })
})

describe('validateQRBatchCount', () => {
  it('未勾选或多于上限时返回错误文案', () => {
    expect(validateQRBatchCount(0)).toContain('勾选')
    expect(validateQRBatchCount(QR_MAX_BATCH + 1)).toContain(String(QR_MAX_BATCH))
  })

  it('上限内通过', () => {
    expect(validateQRBatchCount(1)).toBeNull()
    expect(validateQRBatchCount(QR_MAX_BATCH)).toBeNull()
  })
})
