<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus/es/components/message/index'
import type { FormRules, FormInstance } from 'element-plus'
import { User, Lock, Key } from '@element-plus/icons-vue'
import { useAuthStore } from '@/stores/auth'
import { getOidcStatus, getSamlStatus, type OidcStatus, type SamlStatus } from '@/api/auth'
import { locale, t, toggleLocale } from '@/i18n'

function switchLanguage() {
  toggleLocale()
  window.location.reload()
}

const router = useRouter()
const route = useRoute()
const authStore = useAuthStore()

const formRef = ref<FormInstance>()
const loading = ref(false)
const totpRequired = ref(false)
// v1.17：企业单点登录（OIDC）——开关由后端公开状态接口决定，点击后整页跳转到
// /admin/api/auth/oidc/login 发起授权码 + PKCE 流程，回调成功后由后端种下会话
// Cookie 并跳回管理台。
const oidc = ref<OidcStatus>({ enabled: false, display_name: '', login_url: '' })
// v1.21：SAML 2.0 单点登录 —— 与 OIDC 并列，由后端公开状态接口决定是否展示。
const saml = ref<SamlStatus>({ enabled: false, display_name: '', login_url: '' })

function ssoRedirectTarget(): string {
  const raw = typeof route.query.redirect === 'string' ? route.query.redirect : ''
  return raw.startsWith('/admin') && !raw.startsWith('//') ? raw : '/admin/dashboard'
}

function handleOidcLogin() {
  const base = oidc.value.login_url || '/admin/api/auth/oidc/login'
  window.location.href = `${base}?redirect=${encodeURIComponent(ssoRedirectTarget())}`
}

function handleSamlLogin() {
  const base = saml.value.login_url || '/admin/api/auth/saml/login'
  window.location.href = `${base}?redirect=${encodeURIComponent(ssoRedirectTarget())}`
}

onMounted(async () => {
  // OIDC 失败沿用 oidc_error；SAML / 统一 SSO 失败使用 sso_error。
  const oidcErr = typeof route.query.oidc_error === 'string' ? route.query.oidc_error : ''
  const ssoErr = typeof route.query.sso_error === 'string' ? route.query.sso_error : ''
  if (ssoErr || oidcErr) ElMessage.error(ssoErr || oidcErr)
  try {
    const st = await getOidcStatus()
    if (st && st.enabled) oidc.value = st
  } catch {
    /* 状态接口不可用时保持仅账号密码登录 */
  }
  try {
    const st = await getSamlStatus()
    if (st && st.enabled) saml.value = st
  } catch {
    /* SAML 状态接口不可用时保持仅账号密码 / OIDC 登录 */
  }
})

const form = reactive({
  username: '',
  password: '',
  totp_code: ''
})

const rules: FormRules = {
  username: [
    { required: true, message: t('请输入用户名'), trigger: 'blur' },
    { min: 2, max: 32, message: t('用户名长度为 2 - 32 个字符'), trigger: 'blur' }
  ],
  password: [
    { required: true, message: t('请输入密码'), trigger: 'blur' },
    { min: 6, max: 64, message: t('密码长度至少 6 位'), trigger: 'blur' }
  ],
  totp_code: [
    { required: true, message: t('请输入 6 位验证码'), trigger: 'blur' },
    { pattern: /^\d{6}$/, message: t('验证码为 6 位数字'), trigger: 'blur' }
  ]
}

async function handleLogin() {
  if (!formRef.value) return
  try {
    await formRef.value.validate()
  } catch {
    return
  }

  loading.value = true
  try {
    const payload = { username: form.username.trim(), password: form.password } as {
      username: string
      password: string
      totp_code?: string
    }
    if (totpRequired.value) payload.totp_code = form.totp_code.trim()
    await authStore.login(payload)
    ElMessage.success(t('登录成功，欢迎回来'))
    const redirect = typeof route.query.redirect === 'string' ? route.query.redirect : '/dashboard'
    router.push(redirect.startsWith('/') ? redirect : '/dashboard')
  } catch (err) {
    const e = err as Error & { data?: unknown }
    const data = e.data as { totp_required?: boolean } | undefined
    if (data?.totp_required) {
      totpRequired.value = true
      ElMessage.warning(t('该账号已开启两步验证，请输入验证码'))
      // 聚焦验证码输入
      setTimeout(() => {
        const input = document.querySelector<HTMLInputElement>('input[name="totp"]')
        input?.focus()
      }, 100)
      return
    }
    ElMessage.error(err instanceof Error ? err.message : t('登录失败，请检查用户名或密码'))
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="login">
    <!-- 品牌介绍 -->
    <aside class="login__aside">
      <div class="aside-brand">
        <div class="brand-mark" aria-hidden="true">↗</div>
        <div class="brand-text">
          <span class="brand-name">{{ t('DWZ 短网址') }}</span>
          <span class="brand-sub">{{ t('管理后台') }}</span>
        </div>
      </div>

      <div class="aside-main">
        <h1 class="aside-title">{{ t('让每一条短链都清晰可控。') }}</h1>
        <p class="aside-desc">
          {{ t('创建短链、查看访问趋势、管理域名与权限，日常运营所需的操作都集中在一个工作台里。') }}
        </p>
        <ul class="aside-points">
          <li><span class="point-dot" aria-hidden="true"></span>{{ t('短链创建、分组与批量管理') }}</li>
          <li><span class="point-dot" aria-hidden="true"></span>{{ t('点击趋势、来源与地域统计') }}</li>
          <li><span class="point-dot" aria-hidden="true"></span>{{ t('角色权限、操作审计与安全防护') }}</li>
        </ul>
      </div>

      <p class="aside-foot">{{ t('简单、稳健、专注于短网址管理') }}</p>
    </aside>

    <!-- 登录表单 -->
    <main class="login__panel">
      <div class="panel-inner">
        <button
          type="button"
          class="panel-locale"
          data-testid="login-locale-toggle"
          :aria-label="`${locale === 'zh-CN' ? 'EN' : '中文'} · ${t('切换语言')}`"
          :title="t('切换语言')"
          @click="switchLanguage"
        >
          {{ locale === 'zh-CN' ? 'EN' : '中文' }}
        </button>
        <div class="panel-brand">
          <div class="brand-mark" aria-hidden="true">↗</div>
          <span>{{ t('DWZ 短网址 · 管理后台') }}</span>
        </div>

        <h2 class="panel-title">{{ t('登录管理后台') }}</h2>
        <p class="panel-sub">{{ t('请输入管理员账号和密码') }}</p>

        <el-form
          ref="formRef"
          :model="form"
          :rules="rules"
          size="large"
          class="panel-form"
          @submit.prevent="handleLogin"
        >
          <el-form-item prop="username">
            <el-input
              v-model="form.username"
              :placeholder="t('用户名')"
              :prefix-icon="User"
              clearable
              autocomplete="username"
            />
          </el-form-item>
          <el-form-item prop="password">
            <el-input
              v-model="form.password"
              type="password"
              :placeholder="t('密码')"
              show-password
              :prefix-icon="Lock"
              autocomplete="current-password"
              @keyup.enter="handleLogin"
            />
          </el-form-item>

          <el-form-item v-if="totpRequired" prop="totp_code">
            <el-input
              v-model="form.totp_code"
              name="totp"
              :placeholder="t('6 位动态验证码')"
              :prefix-icon="Key"
              maxlength="6"
              inputmode="numeric"
              autocomplete="one-time-code"
              @keyup.enter="handleLogin"
            />
          </el-form-item>

          <el-button type="primary" class="submit" :loading="loading" @click="handleLogin">
            {{ t('登录') }}
          </el-button>
        </el-form>

        <template v-if="oidc.enabled || saml.enabled">
          <div class="sso-divider">
            <span>{{ t('或') }}</span>
          </div>
          <div class="sso-list">
            <el-button
              v-if="oidc.enabled"
              class="sso-btn"
              size="large"
              data-testid="oidc-login"
              @click="handleOidcLogin"
            >
              {{ t('使用 {name} 登录', { name: oidc.display_name || 'SSO' }) }}
            </el-button>
            <el-button
              v-if="saml.enabled"
              class="sso-btn"
              size="large"
              data-testid="saml-login"
              @click="handleSamlLogin"
            >
              {{ t('使用 {name} 登录', { name: saml.display_name || 'SAML SSO' }) }}
            </el-button>
          </div>
        </template>

        <p class="panel-foot">{{ t('仅限授权管理员访问 · 所有操作都会被审计记录') }}</p>
      </div>
    </main>
  </div>
</template>

<style scoped>
.login {
  display: flex;
  min-height: 100vh;
  background: var(--dwz-paper);
}

/* ---------------- 品牌侧 ---------------- */
.login__aside {
  width: 42%;
  min-width: 420px;
  max-width: 560px;
  padding: 40px 48px;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  background: #0b1220;
  color: #e2e8f0;
}

.aside-brand {
  display: flex;
  align-items: center;
  gap: 12px;
}

.brand-mark {
  width: 36px;
  height: 36px;
  flex-shrink: 0;
  display: grid;
  place-items: center;
  border-radius: 10px;
  background: var(--dwz-petrol);
  color: #ffffff;
  font-size: 18px;
  font-weight: 700;
  line-height: 1;
}

.brand-text {
  display: flex;
  flex-direction: column;
  line-height: 1.3;
}

.brand-name {
  font-size: 16px;
  font-weight: 700;
  color: #f8fafc;
}

.brand-sub {
  font-size: 12px;
  color: #94a3b8;
}

.aside-main {
  margin: 40px 0;
}

.aside-title {
  margin: 0 0 18px;
  font-size: 38px;
  line-height: 1.28;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: #f8fafc;
}

.aside-desc {
  margin: 0 0 28px;
  max-width: 400px;
  font-size: 14.5px;
  line-height: 1.8;
  color: #cbd5e1;
}

.aside-points {
  margin: 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 12px;
  font-size: 14px;
  color: #e2e8f0;
}

.aside-points li {
  display: flex;
  align-items: center;
  gap: 10px;
}

.point-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #60a5fa;
  flex-shrink: 0;
}

.aside-foot {
  margin: 0;
  font-size: 12px;
  color: #94a3b8;
}

/* ---------------- 表单侧 ---------------- */
.login__panel {
  position: relative;
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 32px 24px;
  background: var(--dwz-paper);
}

.panel-locale {
  position: absolute;
  top: 20px;
  right: 24px;
  padding: 4px 10px;
  border: 1px solid var(--dwz-line);
  border-radius: 999px;
  background: var(--dwz-surface);
  color: var(--dwz-text-dim);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}
.panel-locale:hover {
  color: var(--dwz-ink);
  border-color: var(--dwz-petrol);
}

.panel-inner {
  width: 100%;
  max-width: 380px;
}

.panel-brand {
  display: none;
  align-items: center;
  gap: 10px;
  margin-bottom: 28px;
  font-size: 14px;
  font-weight: 600;
  color: var(--dwz-text);
}

.panel-title {
  margin: 0;
  font-size: 28px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--dwz-text);
}

.panel-sub {
  margin: 8px 0 28px;
  font-size: 13.5px;
  color: var(--dwz-text-dim);
}

.panel-form :deep(.el-input__wrapper) {
  padding: 4px 14px;
  border-radius: 10px;
}

.panel-form :deep(.el-form-item) {
  margin-bottom: 20px;
}

.submit {
  width: 100%;
  height: 44px;
  margin-top: 4px;
  font-size: 15px;
  font-weight: 600;
  border-radius: 10px;
}

.panel-foot {
  margin: 24px 0 0;
  text-align: center;
  font-size: 12px;
  line-height: 1.6;
  color: var(--dwz-text-dim);
}

@media (max-width: 960px) {
  .login__aside {
    display: none;
  }

  .panel-brand {
    display: flex;
  }
}
.sso-divider {
  display: flex;
  align-items: center;
  gap: 12px;
  margin: 18px 0 14px;
  color: var(--dwz-text-dim);
  font-size: 12.5px;
}

.sso-divider::before,
.sso-divider::after {
  content: '';
  flex: 1;
  height: 1px;
  background: var(--dwz-line);
}

.sso-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.sso-btn {
  width: 100%;
}
</style>
