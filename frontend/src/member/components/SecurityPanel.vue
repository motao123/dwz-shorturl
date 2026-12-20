<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import QRCode from 'qrcode'
import { copyText } from '@/utils/clipboard'
import {
  getTotpStatus,
  provisionTotp,
  enableTotp,
  disableTotp,
  regenerateRecoveryCodes,
  getMemberSessions,
  revokeMemberSession,
  revokeOtherMemberSessions,
  type MemberTotpStatus,
  type MemberSessionItem
} from '../api'

defineProps<{ member: any }>()
const emit = defineEmits<{ (e: 'changed'): void }>()

const status = ref<MemberTotpStatus>({ enabled: false, recovery_codes_remaining: 0 })
const statusLoading = ref(false)

async function loadStatus() {
  statusLoading.value = true
  try {
    status.value = await getTotpStatus()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '加载两步验证状态失败')
  } finally {
    statusLoading.value = false
  }
}

const sessions = ref<MemberSessionItem[]>([])
const sessionsLoading = ref(false)

async function loadSessions() {
  sessionsLoading.value = true
  try {
    const res = await getMemberSessions()
    sessions.value = res.sessions ?? []
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '加载登录设备失败')
  } finally {
    sessionsLoading.value = false
  }
}

function reloadAll() {
  void loadStatus()
  void loadSessions()
}

/* ---------------- 开启 / 关闭 / 重新生成恢复码 ---------------- */

const totpDialog = ref(false)
const totpMode = ref<'enable' | 'disable' | 'regen'>('enable')
const totpBusy = ref(false)
const provisionedSecret = ref('')
const provisionedUri = ref('')
const provisionedQr = ref('')
const totpPassword = ref('')
const totpCode = ref('')
const totpRecovery = ref('')
const newRecoveryCodes = ref<string[]>([])

const dialogTitle = ref('')

function resetTotpDialog() {
  totpPassword.value = ''
  totpCode.value = ''
  totpRecovery.value = ''
  newRecoveryCodes.value = []
  provisionedSecret.value = ''
  provisionedUri.value = ''
  provisionedQr.value = ''
}

async function openEnable() {
  resetTotpDialog()
  totpMode.value = 'enable'
  dialogTitle.value = '开启两步验证'
  totpDialog.value = true
  totpBusy.value = true
  try {
    const prov = await provisionTotp()
    provisionedSecret.value = prov.secret
    provisionedUri.value = prov.uri
    provisionedQr.value = await QRCode.toDataURL(prov.uri, { width: 200, margin: 1 })
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '生成密钥失败')
    totpDialog.value = false
  } finally {
    totpBusy.value = false
  }
}

function openDisable() {
  resetTotpDialog()
  totpMode.value = 'disable'
  dialogTitle.value = '关闭两步验证'
  totpDialog.value = true
}

function openRegen() {
  resetTotpDialog()
  totpMode.value = 'regen'
  dialogTitle.value = '重新生成恢复码'
  totpDialog.value = true
}

function secondFactorInput() {
  const code = totpCode.value.trim()
  const recovery = totpRecovery.value.trim()
  return { code, recovery }
}

async function submitTotpDialog() {
  if (!totpPassword.value) {
    ElMessage.warning('请输入当前登录密码')
    return
  }
  if (totpMode.value === 'enable') {
    if (!/^\d{6}$/.test(totpCode.value.trim())) {
      ElMessage.warning('请输入验证器 App 显示的 6 位验证码')
      return
    }
    totpBusy.value = true
    try {
      const res = await enableTotp(totpPassword.value, totpCode.value.trim(), provisionedSecret.value)
      newRecoveryCodes.value = res.recovery_codes ?? []
      status.value = {
        enabled: true,
        recovery_codes_remaining: newRecoveryCodes.value.length
      }
      emit('changed')
      ElMessage.success('两步验证已开启，请立即保存恢复码')
    } catch (err) {
      ElMessage.error(err instanceof Error ? err.message : '开启失败')
    } finally {
      totpBusy.value = false
    }
    return
  }
  const { code, recovery } = secondFactorInput()
  if (!/^\d{6}$/.test(code) && !recovery) {
    ElMessage.warning('请输入 6 位动态验证码，或使用一个恢复码')
    return
  }
  totpBusy.value = true
  try {
    if (totpMode.value === 'disable') {
      await disableTotp(totpPassword.value, { code, recoveryCode: recovery })
      ElMessage.success('两步验证已关闭')
      totpDialog.value = false
      emit('changed')
      await loadStatus()
    } else {
      const res = await regenerateRecoveryCodes(totpPassword.value, { code, recoveryCode: recovery })
      newRecoveryCodes.value = res.recovery_codes ?? []
      status.value.recovery_codes_remaining = newRecoveryCodes.value.length
      ElMessage.success('恢复码已重新生成，请立即保存')
    }
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '操作失败')
  } finally {
    totpBusy.value = false
  }
}

function finishRecoveryDialog() {
  totpDialog.value = false
  resetTotpDialog()
  void loadStatus()
  emit('changed')
}

async function copyRecoveryCodes() {
  try {
    await copyText(newRecoveryCodes.value.join('\n'))
    ElMessage.success('恢复码已复制')
  } catch {
    ElMessage.error('复制失败，请手动选择复制')
  }
}

async function copySecret() {
  try {
    await copyText(provisionedSecret.value)
    ElMessage.success('密钥已复制')
  } catch {
    ElMessage.error('复制失败，请手动选择复制')
  }
}

/* ---------------- 登录设备 ---------------- */

async function handleRevokeSession(item: MemberSessionItem) {
  try {
    await ElMessageBox.confirm(
      `确定退出设备「${item.device || '未知设备'}」的登录吗？该设备需重新登录。`,
      '退出该设备',
      {
        confirmButtonText: '退出该设备',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )
  } catch {
    return
  }
  try {
    await revokeMemberSession(item.id)
    ElMessage.success('已退出该设备')
    await loadSessions()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '操作失败')
  }
}

async function handleRevokeOthers() {
  try {
    await ElMessageBox.confirm('确定退出除当前设备外的所有登录设备吗？这些设备将立即需要重新登录。', '退出其他设备', {
      confirmButtonText: '全部退出',
      cancelButtonText: '取消',
      type: 'warning'
    })
  } catch {
    return
  }
  try {
    const res = await revokeOtherMemberSessions()
    ElMessage.success(res.revoked > 0 ? `已退出 ${res.revoked} 台其他设备` : '没有其他已登录设备')
    await loadSessions()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '操作失败')
  }
}

onMounted(reloadAll)
</script>

<template>
  <div class="sec-grid">
    <section class="sec-card" :class="{ 'is-loading': statusLoading }">
      <div class="sec-head">
        <div class="sec-head__text">
          <h3>两步验证（TOTP）</h3>
          <p>登录时除密码外还需输入身份验证器 App 的 6 位动态码，防止密码泄露后被登录。</p>
        </div>
        <el-tag :type="status.enabled ? 'success' : 'info'" size="small" round effect="light">
          {{ status.enabled ? '已开启' : '未开启' }}
        </el-tag>
      </div>

      <div v-if="status.enabled" class="sec-body">
        <p class="sec-line">
          剩余一次性恢复码：<b class="mono">{{ status.recovery_codes_remaining }}</b> 个
          <span v-if="status.enabled_at" class="sec-dim"
            >· 开启于 {{ new Date(status.enabled_at).toLocaleDateString() }}</span
          >
        </p>
        <p class="sec-hint">
          恢复码仅用于丢失验证器时登录或关闭两步验证；每个恢复码只能使用一次。修改密码、邮箱、注销账号及安全设置时也需通过两步验证。
        </p>
        <div class="sec-actions">
          <el-button size="small" :loading="statusLoading" @click="openRegen">重新生成恢复码</el-button>
          <el-button size="small" type="danger" plain :loading="statusLoading" @click="openDisable"
            >关闭两步验证</el-button
          >
        </div>
      </div>

      <div v-else class="sec-body">
        <p class="sec-hint">开启后请妥善保存一次性恢复码。若手机丢失，可用恢复码登录并重新绑定。</p>
        <div class="sec-actions">
          <el-button size="small" type="primary" :loading="statusLoading" @click="openEnable">开启两步验证</el-button>
          <el-button size="small" text :loading="statusLoading" @click="loadStatus">刷新状态</el-button>
        </div>
      </div>
    </section>

    <section class="sec-card" :class="{ 'is-loading': sessionsLoading }">
      <div class="sec-head">
        <div class="sec-head__text">
          <h3>登录设备</h3>
          <p>查看当前账号已登录的设备；发现不认识的设备时请立即退出并修改密码。</p>
        </div>
        <div class="sec-head__ops">
          <el-button size="small" :loading="sessionsLoading" @click="loadSessions">刷新</el-button>
          <el-button
            size="small"
            type="warning"
            plain
            :disabled="sessions.length <= 1"
            :loading="sessionsLoading"
            @click="handleRevokeOthers"
          >
            退出其他设备
          </el-button>
        </div>
      </div>

      <div v-loading="sessionsLoading" class="sec-body">
        <ul v-if="sessions.length" class="session-list">
          <li v-for="s in sessions" :key="s.id" class="session-item">
            <div class="session-main">
              <div class="session-title">
                <b>{{ s.device || '未知设备' }}</b>
                <el-tag v-if="s.current" size="small" type="success" round effect="plain">当前设备</el-tag>
              </div>
              <span class="sec-dim mono">{{ s.ip || '—' }}</span>
              <small
                >最近活跃 {{ new Date(s.last_active_at).toLocaleString() }} · 登录于
                {{ new Date(s.created_at).toLocaleString() }}</small
              >
            </div>
            <el-button v-if="!s.current" size="small" type="danger" plain @click="handleRevokeSession(s)"
              >退出该设备</el-button
            >
          </li>
        </ul>
        <p v-else class="sec-hint">暂无活跃的登录设备。</p>
      </div>
    </section>
  </div>

  <el-dialog
    v-model="totpDialog"
    :title="dialogTitle"
    width="460px"
    align-center
    :close-on-click-modal="false"
    @closed="resetTotpDialog"
  >
    <div v-loading="totpBusy" class="totp-body">
      <!-- 开启：展示密钥 + 二维码，输入密码与验证码 -->
      <template v-if="totpMode === 'enable' && !newRecoveryCodes.length">
        <p class="sec-step">
          1. 在身份验证器 App（Google Authenticator、Microsoft Authenticator 等）中扫描二维码，或手动添加密钥：
        </p>
        <div class="totp-qr">
          <img v-if="provisionedQr" :src="provisionedQr" alt="TOTP 绑定二维码" width="200" height="200" />
        </div>
        <div class="totp-secret-row">
          <code class="totp-secret mono">{{ provisionedSecret }}</code>
          <el-button size="small" text @click="copySecret">复制密钥</el-button>
        </div>
        <p class="sec-step">2. 输入当前登录密码与 App 显示的 6 位动态验证码完成绑定：</p>
        <el-form label-width="86px">
          <el-form-item label="当前密码">
            <el-input v-model="totpPassword" type="password" show-password autocomplete="current-password" />
          </el-form-item>
          <el-form-item label="动态验证码">
            <el-input
              v-model="totpCode"
              inputmode="numeric"
              maxlength="6"
              placeholder="6 位数字"
              autocomplete="one-time-code"
            />
          </el-form-item>
        </el-form>
      </template>

      <!-- 关闭 / 重新生成恢复码 -->
      <template v-else-if="!newRecoveryCodes.length">
        <p class="sec-hint">
          {{ totpMode === 'disable' ? '关闭两步验证后，登录只需密码。' : '重新生成后，旧的恢复码全部失效。' }}
          请验证当前密码与动态验证码（或一个仍可用的恢复码）。
        </p>
        <el-form label-width="86px" class="u-mt-12">
          <el-form-item label="当前密码">
            <el-input v-model="totpPassword" type="password" show-password autocomplete="current-password" />
          </el-form-item>
          <el-form-item label="动态验证码">
            <el-input
              v-model="totpCode"
              inputmode="numeric"
              maxlength="6"
              placeholder="6 位数字"
              autocomplete="one-time-code"
            />
          </el-form-item>
          <el-form-item label="或恢复码">
            <el-input v-model="totpRecovery" placeholder="XXXXX-XXXXX" autocomplete="off" />
          </el-form-item>
        </el-form>
      </template>

      <!-- 恢复码一次性展示 -->
      <template v-else>
        <el-alert
          title="请立即保存以下恢复码"
          type="warning"
          :closable="false"
          show-icon
          description="恢复码只显示这一次，关闭弹窗后无法再次查看。每个恢复码仅可使用一次。"
        />
        <ul class="recovery-list">
          <li v-for="code in newRecoveryCodes" :key="code" class="mono">{{ code }}</li>
        </ul>
        <div class="recovery-actions">
          <el-button size="small" @click="copyRecoveryCodes">复制全部</el-button>
        </div>
      </template>
    </div>
    <template #footer>
      <template v-if="newRecoveryCodes.length">
        <el-button type="primary" @click="finishRecoveryDialog">我已安全保存</el-button>
      </template>
      <template v-else>
        <el-button @click="totpDialog = false">取消</el-button>
        <el-button type="primary" :loading="totpBusy" @click="submitTotpDialog">
          {{ totpMode === 'enable' ? '确认开启' : totpMode === 'disable' ? '确认关闭' : '确认生成' }}
        </el-button>
      </template>
    </template>
  </el-dialog>
</template>

<style scoped>
.sec-grid {
  display: grid;
  gap: 14px;
  margin-top: 18px;
}

.sec-card {
  border: 1px solid var(--dwz-line);
  border-radius: 12px;
  padding: 16px;
  background: var(--dwz-surface, #fff);
}

.sec-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.sec-head__text h3 {
  margin: 0 0 4px;
  font-size: 14px;
  color: var(--dwz-ink);
}

.sec-head__text p,
.sec-hint,
.sec-line {
  margin: 0;
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--dwz-text);
}

.sec-dim {
  color: var(--dwz-text-dim);
}

.sec-hint {
  color: var(--dwz-text-dim);
}

.sec-body {
  margin-top: 12px;
  min-height: 44px;
}

.sec-actions,
.sec-head__ops {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
  margin-top: 12px;
}

.sec-head__ops {
  margin-top: 0;
}

.sec-line {
  margin-bottom: 6px;
}

.session-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.session-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  border: 1px solid var(--dwz-line);
  border-radius: 10px;
}

.session-main {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.session-title {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  font-size: 13px;
  color: var(--dwz-ink);
}

.session-main span,
.session-main small {
  font-size: 12px;
  overflow-wrap: anywhere;
}

.totp-body {
  min-height: 120px;
}

.sec-step {
  margin: 0 0 10px;
  font-size: 13px;
  line-height: 1.6;
  color: var(--dwz-text);
}

.totp-qr {
  display: grid;
  place-items: center;
  margin: 8px 0 10px;
}

.totp-secret-row {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  margin-bottom: 14px;
  flex-wrap: wrap;
}

.totp-secret {
  padding: 5px 10px;
  border-radius: 7px;
  background: var(--dwz-surface-2, #f5f7f8);
  font-size: 12.5px;
  letter-spacing: 0.5px;
  overflow-wrap: anywhere;
}

.recovery-list {
  list-style: none;
  margin: 14px 0 0;
  padding: 0;
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

.recovery-list li {
  padding: 8px 10px;
  border: 1px dashed var(--dwz-line);
  border-radius: 8px;
  text-align: center;
  font-size: 13px;
  color: var(--dwz-ink);
  user-select: all;
}

.recovery-actions {
  margin-top: 12px;
  display: flex;
  justify-content: flex-end;
}

@media (max-width: 640px) {
  .session-item {
    align-items: flex-start;
    flex-direction: column;
  }

  .sec-head__ops {
    width: 100%;
  }
}
</style>
