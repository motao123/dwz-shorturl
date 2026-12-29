<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus/es/components/message/index'
import type { FormRules, FormInstance } from 'element-plus'
import { Sunny, Moon } from '@element-plus/icons-vue'
import { useThemeStore } from '@/stores/theme'
import { resolveSiteRedirect } from '@/utils/redirect'
import { fetchSession, login, register, requestPasswordReset, sendSmsCode, sendVerification } from '../api'

const router = useRouter()
const route = useRoute()
const themeStore = useThemeStore()

// 登录成功后跳回 redirect 参数指定的页面（仅允许站内路径），否则进入会员中心。
// 解析与开放重定向防护见 utils/redirect.ts：除根路径外也接受相对值，因为静态首页在
// 子目录部署（/short/）里拼不出正确的根绝对路径（#48）。本 SPA 固定挂在
// <root>/member/ 下，所以站点根就是 baseURI 的上两级。
const siteRoot = new URL('..', document.baseURI).href
const redirectTo = computed(() => resolveSiteRedirect(route.query.redirect, siteRoot, '/'))

const loading = ref(false)
const mode = ref<'login' | 'register' | 'forgot'>('login')
const formRef = ref<FormInstance>()
const forgotEmail = ref('')
const forgotLoading = ref(false)

const form = reactive({
  username: '',
  email: '',
  phone: '',
  password: '',
  totp_code: '',
  recovery_code: '',
  agreed: false
})

// v1.33 注册设置：后台可关闭注册、选择邮箱/手机号注册方式，并配置短信服务。
const regSettings = reactive({
  enabled: true,
  mode: 'email' as 'email' | 'both' | 'phone',
  smsAvailable: false,
  smsCooldown: 60
})
const registerType = ref<'email' | 'phone'>('email')
const smsCode = ref('')
const smsSending = ref(false)
const smsCountdown = ref(0)
let smsTimer: number | undefined
const phonePattern = /^1[3-9]\d{9}$/

const effectiveRegisterType = computed<'email' | 'phone'>(() => {
  if (regSettings.mode === 'phone') return 'phone'
  if (regSettings.mode === 'both' && regSettings.smsAvailable && registerType.value === 'phone') return 'phone'
  return 'email'
})
const phoneRegistrationBlocked = computed(
  () => mode.value === 'register' && regSettings.mode === 'phone' && !regSettings.smsAvailable
)

onMounted(async () => {
  try {
    const { settings } = await fetchSession()
    regSettings.enabled = settings.registrationEnabled
    regSettings.mode = settings.registrationMode
    regSettings.smsAvailable = settings.smsAvailable
    regSettings.smsCooldown = settings.smsCooldown
  } catch {
    // 会话接口异常时保持默认（邮箱注册）设置，不影响正常登录
  }
})

watch(
  () => regSettings.enabled,
  (enabled) => {
    if (!enabled && mode.value === 'register') mode.value = 'login'
  }
)

onBeforeUnmount(() => {
  if (smsTimer) window.clearInterval(smsTimer)
})

function startSmsCountdown(seconds: number) {
  smsCountdown.value = seconds
  if (smsTimer) window.clearInterval(smsTimer)
  smsTimer = window.setInterval(() => {
    smsCountdown.value -= 1
    if (smsCountdown.value <= 0) {
      smsCountdown.value = 0
      if (smsTimer) window.clearInterval(smsTimer)
      smsTimer = undefined
    }
  }, 1000)
}

async function handleSendSmsCode() {
  if (smsSending.value || smsCountdown.value > 0) return
  const phone = form.phone.trim()
  if (!phonePattern.test(phone)) {
    ElMessage.warning('请输入正确的 11 位手机号')
    return
  }
  smsSending.value = true
  try {
    const { cooldown } = await sendSmsCode(phone)
    ElMessage.success('验证码已发送，请查收短信')
    startSmsCountdown(cooldown)
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '验证码发送失败')
  } finally {
    smsSending.value = false
  }
}

// 已开启两步验证的账号：密码校验通过但未带验证码时，后端返回 totp_required，
// 这里展开验证码 / 恢复码输入框，第二次提交一并带上。
const totpRequired = ref(false)
watch(
  () => [mode.value, form.username],
  () => {
    if (mode.value !== 'login') {
      totpRequired.value = false
    } else if (totpRequired.value) {
      // 切换账号后不沿用上一个账号的两步验证状态
      totpRequired.value = false
      form.totp_code = ''
      form.recovery_code = ''
    }
  }
)

const rules = computed<FormRules>(() => ({
  username: [
    { required: true, message: '请输入用户名', trigger: 'blur' },
    { min: 2, max: 32, message: '用户名 2-32 位', trigger: 'blur' }
  ],
  email: [
    {
      validator: (_r, v, cb) => {
        if (mode.value !== 'register' || effectiveRegisterType.value !== 'email') return cb()
        const value = String(v ?? '').trim()
        if (!value) return cb(new Error('请输入邮箱'))
        if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value)) return cb(new Error('邮箱格式不正确'))
        cb()
      },
      trigger: 'blur'
    }
  ],
  agreed: [
    {
      validator: (_r, v, cb) => {
        if (mode.value !== 'register') return cb()
        if (!v) return cb(new Error('请先阅读并同意《用户协议》与《隐私政策》'))
        cb()
      },
      trigger: 'change'
    }
  ],
  password: [
    { required: true, message: '请输入密码', trigger: 'blur' },
    { min: 8, max: 64, message: '密码 8-64 位', trigger: 'blur' },
    {
      validator: (_r, v, cb) => {
        if (mode.value === 'login' || !v) return cb()
        if (!/[A-Za-z]/.test(v) || !/[0-9]/.test(v)) return cb(new Error('密码需同时包含字母和数字'))
        cb()
      },
      trigger: 'blur'
    }
  ]
}))

async function submit() {
  if (!formRef.value) return
  try {
    await formRef.value.validate()
  } catch {
    return
  }
  if (mode.value === 'register' && effectiveRegisterType.value === 'phone') {
    if (!phonePattern.test(form.phone.trim())) {
      ElMessage.warning('请输入正确的 11 位手机号')
      return
    }
    if (!/^\d{6}$/.test(smsCode.value.trim())) {
      ElMessage.warning('请输入 6 位短信验证码')
      return
    }
  }
  loading.value = true
  try {
    if (mode.value === 'login') {
      const totpCode = form.totp_code.trim()
      const recoveryCode = form.recovery_code.trim()
      if (totpRequired.value && !/^\d{6}$/.test(totpCode) && !recoveryCode) {
        ElMessage.warning('请输入 6 位动态验证码，或使用恢复码')
        return
      }
      await login(form.username.trim(), form.password, totpCode, recoveryCode)
      totpRequired.value = false
      ElMessage.success('登录成功')
    } else if (effectiveRegisterType.value === 'phone') {
      await register(form.username.trim(), '', form.password, {
        phone: form.phone.trim(),
        smsCode: smsCode.value.trim()
      })
      ElMessage.success('注册成功')
    } else {
      await register(form.username.trim(), form.email.trim(), form.password)
      // 注册后自动发送邮箱验证邮件（失败不阻断注册，但必须如实告知用户）。
      // 原先无条件提示「验证邮件已发送」会让未配置 SMTP 的站点用户一直空等。
      let verifySent = true
      try {
        await sendVerification(form.email.trim())
      } catch {
        verifySent = false
      }
      if (verifySent) {
        ElMessage.success('注册成功，验证邮件已发送至您的邮箱（24 小时内有效），验证后可解锁批量生成')
      } else {
        ElMessage.warning('注册成功，但验证邮件发送失败：请到会员中心「重新发送验证邮件」，或联系管理员配置邮件服务')
      }
    }
    if (redirectTo.value !== '/') {
      // 有 redirect 参数时整页跳转（如返回首页批量区）
      window.location.href = redirectTo.value
    } else {
      router.push('/')
    }
  } catch (err) {
    const e = err as Error & { code?: number; totpRequired?: boolean }
    if (e.totpRequired) {
      totpRequired.value = true
      ElMessage.warning(e.message || '请输入两步验证码')
    } else if (e.code === 10027) {
      ElMessage.error(e.message || '两步验证码不正确')
    } else {
      ElMessage.error(e instanceof Error ? e.message : '操作失败')
    }
  } finally {
    loading.value = false
  }
}

async function handleForgot() {
  if (!forgotEmail.value.trim()) {
    ElMessage.warning('请输入注册邮箱')
    return
  }
  forgotLoading.value = true
  try {
    await requestPasswordReset(forgotEmail.value.trim())
    ElMessage.success('重置邮件已发送，请查收邮箱（30 分钟内有效）')
    mode.value = 'login'
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '发送失败')
  } finally {
    forgotLoading.value = false
  }
}
</script>

<template>
  <div class="login-wrap member-login">
    <button
      class="theme-toggle"
      :aria-label="themeStore.dark ? '切换到浅色主题' : '切换到深色主题'"
      :title="themeStore.dark ? '切换到浅色' : '切换到深色'"
      @click="themeStore.toggle()"
    >
      <el-icon :size="17"><component :is="themeStore.dark ? Sunny : Moon" /></el-icon>
    </button>
    <!-- 用 <main> 包住登录卡片：登录页此前整页没有 main 地标，
         读屏用户无法跳到主内容，Lighthouse 的 landmark-one-main 也会扣分。 -->
    <main class="login-card">
      <h1 class="brand">短网址 <span>· 会员中心</span></h1>
      <el-tabs v-model="mode" stretch>
        <el-tab-pane label="登录" name="login" />
        <el-tab-pane v-if="regSettings.enabled" label="注册" name="register" />
        <el-tab-pane label="忘记密码" name="forgot" />
      </el-tabs>

      <!-- 忘记密码 -->
      <el-form v-if="mode === 'forgot'" @submit.prevent="handleForgot">
        <el-form-item>
          <el-input v-model="forgotEmail" placeholder="注册邮箱" size="large" @keyup.enter="handleForgot" />
        </el-form-item>
        <el-button type="primary" size="large" class="submit" :loading="forgotLoading" @click="handleForgot">
          发送重置邮件
        </el-button>
      </el-form>

      <p v-else-if="mode === 'register' && !regSettings.enabled" class="register-closed">
        当前站点已关闭新用户注册，如需账号请联系管理员。
      </p>

      <p v-else-if="phoneRegistrationBlocked" class="register-closed">
        当前站点要求使用手机号注册，但短信服务尚未开放，请稍后再试或联系管理员。
      </p>

      <el-form v-else ref="formRef" :model="form" :rules="rules" label-position="top" @submit.prevent="submit">
        <el-form-item v-if="mode === 'register' && regSettings.mode === 'both' && regSettings.smsAvailable">
          <el-radio-group v-model="registerType" size="large" class="register-type">
            <el-radio-button value="email">邮箱注册</el-radio-button>
            <el-radio-button value="phone">手机号注册</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <el-form-item prop="username">
          <el-input v-model="form.username" placeholder="用户名" size="large" />
        </el-form-item>
        <el-form-item v-if="mode === 'register' && effectiveRegisterType === 'email'" prop="email">
          <el-input v-model="form.email" placeholder="邮箱" size="large" />
        </el-form-item>
        <template v-if="mode === 'register' && effectiveRegisterType === 'phone'">
          <el-form-item>
            <el-input
              v-model="form.phone"
              placeholder="手机号"
              size="large"
              maxlength="11"
              inputmode="numeric"
              autocomplete="tel"
            />
          </el-form-item>
          <el-form-item>
            <div class="sms-row">
              <el-input
                v-model="smsCode"
                placeholder="6 位短信验证码"
                size="large"
                maxlength="6"
                inputmode="numeric"
                autocomplete="one-time-code"
              />
              <el-button
                size="large"
                class="sms-btn"
                :loading="smsSending"
                :disabled="smsCountdown > 0"
                @click="handleSendSmsCode"
              >
                {{ smsCountdown > 0 ? `${smsCountdown} 秒后重发` : '获取验证码' }}
              </el-button>
            </div>
          </el-form-item>
        </template>
        <el-form-item prop="password">
          <el-input
            v-model="form.password"
            type="password"
            show-password
            placeholder="密码"
            size="large"
            @keyup.enter="submit"
          />
        </el-form-item>
        <el-form-item v-if="mode === 'login' && totpRequired" prop="totp_code">
          <el-input
            v-model="form.totp_code"
            placeholder="6 位动态验证码（身份验证器 App）"
            inputmode="numeric"
            maxlength="6"
            autocomplete="one-time-code"
            size="large"
            @keyup.enter="submit"
          />
        </el-form-item>
        <el-form-item v-if="mode === 'login' && totpRequired" prop="recovery_code">
          <el-input
            v-model="form.recovery_code"
            placeholder="或输入一次性恢复码"
            autocomplete="off"
            size="large"
            @keyup.enter="submit"
          />
        </el-form-item>
        <p v-if="mode === 'login' && totpRequired" class="totp-tip">
          该账号已开启两步验证：输入验证器 App 中的 6 位动态码，或使用任一未用过的恢复码。
        </p>
        <el-form-item v-if="mode === 'register'" prop="agreed">
          <el-checkbox v-model="form.agreed">
            我已阅读并同意
            <a href="/terms.html" target="_blank" rel="noopener">《用户协议》</a>与
            <a href="/privacy.html" target="_blank" rel="noopener">《隐私政策》</a>
          </el-checkbox>
        </el-form-item>
        <el-button type="primary" size="large" class="submit" :loading="loading" @click="submit">
          {{ mode === 'login' ? (totpRequired ? '验证并登录' : '登 录') : '注 册' }}
        </el-button>
      </el-form>

      <p class="foot"><a href="/">← 返回首页</a></p>
    </main>
  </div>
</template>

<style scoped>
/* 与管理台共用一套墨青主题 token（--dwz-petrol），不再使用与其他端割裂的
   深青渐变，避免会员从首页跳到登录页时「像换了一个站点」。 */
.login-wrap {
  min-height: 100vh;
  display: grid;
  place-items: center;
  background:
    radial-gradient(
      1200px 600px at 50% -10%,
      color-mix(in srgb, var(--dwz-petrol, #155eef) 10%, transparent),
      transparent 70%
    ),
    var(--el-bg-color-page, #f5f7f8);
  padding: 20px;
}

.theme-toggle {
  position: fixed;
  top: 18px;
  right: 18px;
  display: grid;
  width: 38px;
  height: 38px;
  place-items: center;
  border: 1px solid rgba(255, 255, 255, 0.25);
  border-radius: 10px;
  background: rgba(255, 255, 255, 0.08);
  color: #fff;
  cursor: pointer;
  transition: background 0.15s ease;
}

.theme-toggle:hover {
  background: rgba(255, 255, 255, 0.18);
}

.login-card {
  width: 380px;
  padding: 32px;
  background: #fff;
  border-radius: 14px;
  box-shadow: 0 20px 50px rgba(0, 0, 0, 0.3);
}

.brand {
  margin: 0 0 20px;
  font-size: 22px;
  color: var(--dwz-petrol);
  text-align: center;
}

.brand span {
  font-size: 13px;
  /* #9aa7aa 在白底上只有 2.5:1（Lighthouse color-contrast 判红）；
     用 --dwz-text-dim（#667085，4.97:1）。 */
  color: var(--dwz-text-dim);
  font-weight: 400;
}

.submit {
  width: 100%;
  margin-top: 6px;
}

.totp-tip {
  margin: -6px 0 12px;
  font-size: 12px;
  line-height: 1.5;
  color: #9aa7aa;
}

.foot {
  margin: 18px 0 0;
  text-align: center;
  font-size: 13px;
}

.foot a {
  color: var(--dwz-petrol);
  text-decoration: none;
}

.register-closed {
  margin: 8px 0 0;
  padding: 18px 16px;
  border-radius: 10px;
  background: var(--el-fill-color-light, #f5f7fa);
  color: var(--dwz-text-dim, #667085);
  font-size: 13px;
  line-height: 1.7;
  text-align: center;
}

.register-type {
  display: flex;
  width: 100%;
}

.register-type :deep(.el-radio-button) {
  flex: 1;
}

.register-type :deep(.el-radio-button__inner) {
  width: 100%;
}

.sms-row {
  display: flex;
  gap: 8px;
  width: 100%;
}

.sms-row .el-input {
  flex: 1;
  min-width: 0;
}

.sms-btn {
  flex: 0 0 auto;
  min-width: 108px;
}
</style>
