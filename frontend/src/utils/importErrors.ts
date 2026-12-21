/** 导入失败明细 CSV 生成（v1.23 导入向导弹出报告）。
 *
 * `errors` 是后端 `finishImport` 返回的 `"<rowIndex>: <message>"` 列表（下标从 0 开始），
 * `previewRows` 是预览接口返回的逐行数据。按下标把失败行还原成
 * 序号 / 目标网址 / 标题 / 自定义短码 / 错误信息 五列，带 UTF-8 BOM 便于 Excel 直接打开。
 */
export interface ImportPreviewRowLike {
  index: number
  url: string
  title?: string
  custom?: string
}

function csvCell(value: unknown): string {
  const s = String(value ?? '')
  return '"' + s.replace(/"/g, '""') + '"'
}

export function buildImportErrorCsv(errors: string[], previewRows: ImportPreviewRowLike[]): string {
  const lines = ['序号,目标网址,标题,自定义短码,错误信息']
  errors.forEach((raw, i) => {
    const m = /^(\d+):\s?(.*)$/.exec(String(raw))
    const idx = m ? Number(m[1]) : -1
    const row = idx >= 0 ? previewRows.find((r) => r.index === idx) : undefined
    const message = m ? m[2] : String(raw)
    lines.push(
      [String(idx >= 0 ? idx + 1 : i + 1), row?.url ?? '', row?.title ?? '', row?.custom ?? '', message]
        .map(csvCell)
        .join(',')
    )
  })
  return '\ufeff' + lines.join('\r\n') + '\r\n'
}
