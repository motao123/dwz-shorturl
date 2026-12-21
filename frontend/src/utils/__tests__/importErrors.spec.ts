import { describe, it, expect } from 'vitest'
import { buildImportErrorCsv } from '../importErrors'

describe('buildImportErrorCsv', () => {
  it('按错误下标还原失败行的 URL / 标题 / 短码并转义引号', () => {
    const csv = buildImportErrorCsv(
      ['0: url is empty', '2: 自定义短码已被占用'],
      [
        { index: 0, url: '', title: '', custom: '' },
        { index: 1, url: 'https://example.com/ok', title: 'Title "A"', custom: 'cd34ef' },
        { index: 2, url: 'https://example.com/taken', title: 'Taken', custom: 'ab12cd' }
      ]
    )
    expect(csv.startsWith('\ufeff')).toBe(true)
    const lines = csv.slice(1).trim().split('\r\n')
    expect(lines[0]).toBe('序号,目标网址,标题,自定义短码,错误信息')
    expect(lines[1]).toBe('"1","","","","url is empty"')
    expect(lines[2]).toBe('"3","https://example.com/taken","Taken","ab12cd","自定义短码已被占用"')
  })

  it('错误行无法匹配下标时仍按顺序输出原始错误信息', () => {
    const csv = buildImportErrorCsv(['custom failure'], [])
    const lines = csv.slice(1).trim().split('\r\n')
    expect(lines).toHaveLength(2)
    expect(lines[1]).toBe('"1","","","","custom failure"')
  })
})
