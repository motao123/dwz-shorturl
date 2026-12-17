import { ElMessageBox } from 'element-plus/es/components/message-box/index'

interface DangerConfirmOptions {
  confirmButtonText?: string
  cancelButtonText?: string
}

/**
 * 危险操作确认框：统一强制 red 按钮、禁止点击遮罩误关、区分取消与关闭。
 * 用于删除用户/角色/域名/会员、配置回滚等不可撤销动作（后端另有审计日志）。
 * 调用方 catch 到异常即视为用户取消。
 */
export function confirmDanger(message: string, title: string, options: DangerConfirmOptions = {}) {
  return ElMessageBox.confirm(message, title, {
    type: 'warning',
    confirmButtonText: options.confirmButtonText ?? '确认',
    cancelButtonText: options.cancelButtonText ?? '取消',
    confirmButtonClass: 'el-button--danger',
    closeOnClickModal: false,
    distinguishCancelAndClose: true
  })
}
