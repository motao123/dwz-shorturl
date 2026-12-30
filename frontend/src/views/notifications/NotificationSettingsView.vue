<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { Delete, DocumentCopy, Edit, Key, Lock, Plus, Promotion, Refresh, Setting } from '@element-plus/icons-vue'
import dayjs from 'dayjs'
import { t } from '@/i18n'
import { confirmDanger } from '@/utils/confirm'
import { copyText } from '@/utils/clipboard'
import { hasPermission } from '@/utils/permission'
import { useResponsive } from '@/composables/useResponsive'
import TableSkeleton from '@/components/TableSkeleton.vue'
import {
  createNotificationChannel,
  deleteNotificationChannel,
  getNotificationGatewayToken,
  listNotificationChannels,
  testNotificationChannel,
  updateNotificationChannel,
  type NotificationChannel,
  type NotificationChannelConfig,
  type NotificationChannelType
} from '@/api/notificationChannels'

type WebhookMethod = 'POST' | 'PUT' | 'GET'

interface ChannelFormModel {
  name: string
  type: NotificationChannelType
  enabled: boolean
  url: string
  at_all: boolean
  at_mobiles: string
  bot_token: string
  chat_id: string
  topic_id: number | null
  app_token: string
  uids: string
  topic_ids: string
  method: WebhookMethod
  headers: string
  content_type: string
  body_template: string
}

interface TypeOption {
  value: NotificationChannelType
  label: string
  hint: string
}

const { isMobile } = useResponsive()
const canManage = computed(() => hasPermission('configs.update'))

const loading = ref(false)
const refreshing = ref(false)
const initialized = ref(false)
const rows = ref<NotificationChannel[]>([])
const showSkeleton = computed(() => loading.value && !initialized.value)
const skeletonWidths = ['minmax(140px, 1.4fr)', '150px', '120px', '150px', 'minmax(220px, 1.3fr)']

const typeOptions = computed<TypeOption[]>(() => [
  { value: 'wecom', label: t('企业微信群机器人'), hint: t('通过群机器人 Webhook 发送 Markdown 告警。') },
  { value: 'dingtalk', label: t('钉钉群机器人'), hint: t('通过群机器人 Webhook 发送 Markdown 告警，可选 @成员。') },
  { value: 'feishu', label: t('飞书群机器人'), hint: t('通过群机器人 Webhook 发送卡片消息。') },
  { value: 'telegram', label: t('Telegram Bot'), hint: t('通过 Telegram Bot 发送 HTML 消息。') },
  { value: 'wxpusher', label: t('WxPusher'), hint: t('通过 WxPusher 推送 Markdown 消息。') },
  { value: 'webhook', label: t('自定义 Webhook'), hint: t('向任意 HTTP(S) 地址发送告警，建议使用 HTTPS。') }
])

const bodyTemplatePlaceholder = '{"title":"{title}","content":"{content}","status":"{status}"}'

function typeLabel(type: NotificationChannelType): string {
  return typeOptions.value.find((o) => o.value === type)?.label ?? type
}

function emptyChannelForm(): ChannelFormModel {
  return {
    name: '',
    type: 'wecom',
    enabled: true,
    url: '',
    at_all: false,
    at_mobiles: '',
    bot_token: '',
    chat_id: '',
    topic_id: null,
    app_token: '',
    uids: '',
    topic_ids: '',
    method: 'POST',
    headers: '',
    content_type: 'application/json',
    body_template: ''
  }
}

const form = reactive<ChannelFormModel>(emptyChannelForm())
const currentTypeHint = computed(() => typeOptions.value.find((o) => o.value === form.type)?.hint ?? '')
const dialogVisible = ref(false)
const editingId = ref<number | null>(null)
const saving = ref(false)
const saveIntent = ref<'save' | 'test' | null>(null)
const dialogTitle = computed(() => (editingId.value !== null ? t('编辑通知渠道') : t('新增通知渠道')))

const testingId = ref<number | null>(null)
const togglingId = ref<number | null>(null)

/** 网关接入信息（仅 configs.update 可见） */
const gatewayOpen = ref(false)
const gatewayToken = ref('')
const gatewayTokenLoading = ref(false)
const gatewayError = ref('')
const gatewayEndpoint = ref('/admin/api/notification-channels/gateway-config')
const gatewayEnvSnippet = computed(
  () => `ALERT_CONFIG_URL=http://127.0.0.1:8088${gatewayEndpoint.value}\nALERT_CONFIG_TOKEN=${gatewayToken.value}`
)

function splitList(raw: string): string[] {
  return raw
    .split(/[\s,，;；]+/)
    .map((item) => item.trim())
    .filter(Boolean)
}

function formatHeaders(headers: Record<string, string> | undefined): string {
  if (!headers) return ''
  return Object.entries(headers)
    .map(([key, value]) => `${key}: ${value}`)
    .join('\n')
}

function parseHeaders(raw: string): Record<string, string> {
  const headers: Record<string, string> = {}
  for (const line of raw.split(/\r?\n/)) {
    const trimmed = line.trim()
    if (!trimmed) continue
    const idx = trimmed.indexOf(':')
    if (idx <= 0) {
      throw new Error(t('请求头格式应为「名称: 值」，每行一个'))
    }
    const key = trimmed.slice(0, idx).trim()
    const value = trimmed.slice(idx + 1).trim()
    if (!key) {
      throw new Error(t('请求头格式应为「名称: 值」，每行一个'))
    }
    headers[key] = value
  }
  return headers
}

function formFromChannel(channel: NotificationChannel): ChannelFormModel {
  const cfg = channel.config || {}
  const method = (cfg.method || 'POST').toUpperCase()
  return {
    name: channel.name,
    type: channel.type,
    enabled: channel.enabled,
    url: cfg.url || '',
    at_all: Boolean(cfg.at_all),
    at_mobiles: (cfg.at_mobiles || []).join(', '),
    bot_token: cfg.bot_token || '',
    chat_id: cfg.chat_id || '',
    topic_id: cfg.topic_id ? Number(cfg.topic_id) : null,
    app_token: cfg.app_token || '',
    uids: (cfg.uids || []).join(', '),
    topic_ids: (cfg.topic_ids || []).join(', '),
    method: method === 'PUT' || method === 'GET' ? method : 'POST',
    headers: formatHeaders(cfg.headers),
    content_type: cfg.content_type || 'application/json',
    body_template: cfg.body_template || ''
  }
}

function buildConfig(): NotificationChannelConfig {
  switch (form.type) {
    case 'wecom':
      return { url: form.url.trim() }
    case 'dingtalk':
      return { url: form.url.trim(), at_all: form.at_all, at_mobiles: splitList(form.at_mobiles) }
    case 'feishu':
      return { url: form.url.trim(), at_all: form.at_all }
    case 'telegram':
      return { bot_token: form.bot_token.trim(), chat_id: form.chat_id.trim(), topic_id: form.topic_id ?? 0 }
    case 'wxpusher':
      return {
        app_token: form.app_token.trim(),
        uids: splitList(form.uids),
        topic_ids: splitList(form.topic_ids)
      }
    case 'webhook': {
      const headers = parseHeaders(form.headers)
      const config: NotificationChannelConfig = {
        url: form.url.trim(),
        method: form.method,
        headers
      }
      if (form.method !== 'GET') {
        config.content_type = form.content_type.trim() || 'application/json'
        config.body_template = form.body_template
      }
      return config
    }
    default:
      return {}
  }
}

async function loadData(silent = false) {
  if (silent) {
    refreshing.value = true
  } else {
    loading.value = true
  }
  try {
    const res = await listNotificationChannels()
    rows.value = Array.isArray(res) ? res : []
    initialized.value = true
  } catch (err) {
    if (!silent) rows.value = []
    ElMessage.error(err instanceof Error ? err.message : t('加载通知渠道失败'))
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

function openCreate() {
  Object.assign(form, emptyChannelForm())
  editingId.value = null
  dialogVisible.value = true
}

function openEdit(row: NotificationChannel) {
  Object.assign(form, formFromChannel(row))
  editingId.value = row.id
  dialogVisible.value = true
}

async function handleSubmit(testAfter = false) {
  if (saving.value) return
  if (!form.name.trim()) {
    ElMessage.warning(t('请填写渠道名称'))
    return
  }
  let config: NotificationChannelConfig
  try {
    config = buildConfig()
  } catch (err) {
    ElMessage.warning(err instanceof Error ? err.message : t('请检查表单内容'))
    return
  }
  saving.value = true
  saveIntent.value = testAfter ? 'test' : 'save'
  try {
    const payload = {
      name: form.name.trim(),
      type: form.type,
      enabled: form.enabled,
      config
    }
    const saved =
      editingId.value !== null
        ? await updateNotificationChannel(editingId.value, payload)
        : await createNotificationChannel(payload)
    ElMessage.success(editingId.value !== null ? t('渠道已更新') : t('渠道已创建'))
    dialogVisible.value = false
    await loadData(true)
    if (testAfter && saved?.id) {
      await runTest(saved)
    }
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('保存失败'))
  } finally {
    saving.value = false
    saveIntent.value = null
  }
}

async function runTest(row: Pick<NotificationChannel, 'id'>) {
  if (testingId.value !== null) return
  testingId.value = row.id
  try {
    await testNotificationChannel(row.id)
    ElMessage.success(t('测试消息已发送，请检查接收端'))
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('测试发送失败'))
  } finally {
    testingId.value = null
  }
}

function handleTest(row: NotificationChannel) {
  void runTest(row)
}

async function handleToggle(row: NotificationChannel) {
  if (togglingId.value !== null) return
  togglingId.value = row.id
  try {
    await updateNotificationChannel(row.id, {
      name: row.name,
      type: row.type,
      enabled: row.enabled,
      config: row.config
    })
    ElMessage.success(row.enabled ? t('渠道已启用') : t('渠道已停用'))
  } catch (err) {
    row.enabled = !row.enabled
    ElMessage.error(err instanceof Error ? err.message : t('操作失败，请重试'))
  } finally {
    togglingId.value = null
  }
}

async function handleRemove(row: NotificationChannel) {
  try {
    await confirmDanger(
      t('确定删除通知渠道「{name}」吗？删除后监控告警将不再推送到该渠道，此操作不可撤销。', { name: row.name }),
      t('删除通知渠道确认'),
      { confirmButtonText: t('删除渠道'), cancelButtonText: t('取消') }
    )
  } catch {
    return
  }
  try {
    await deleteNotificationChannel(row.id)
    ElMessage.success(t('渠道已删除'))
    await loadData(true)
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('删除失败'))
  }
}

async function loadGatewayToken() {
  if (gatewayTokenLoading.value) return
  gatewayTokenLoading.value = true
  gatewayError.value = ''
  try {
    const res = await getNotificationGatewayToken()
    gatewayToken.value = res.token
    if (res.config_path) gatewayEndpoint.value = res.config_path
  } catch (err) {
    gatewayError.value = err instanceof Error ? err.message : t('获取接入令牌失败')
  } finally {
    gatewayTokenLoading.value = false
  }
}

async function copyGatewayToken() {
  if (!gatewayToken.value) return
  try {
    await copyText(gatewayToken.value)
    ElMessage.success(t('令牌已复制'))
  } catch {
    ElMessage.error(t('复制失败，请手动选择复制'))
  }
}

async function copyGatewayEnv() {
  try {
    await copyText(gatewayEnvSnippet.value)
    ElMessage.success(t('接入配置已复制'))
  } catch {
    ElMessage.error(t('复制失败，请手动选择复制'))
  }
}

onMounted(() => loadData(false))
</script>

<template>
  <div class="app-page notify-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">{{ t('通知设置') }}</h1>
        <p class="app-page__desc">
          {{ t('配置监控告警的通知渠道，可分别启用、测试并随时停用；所有渠道凭据均加密保存。') }}
        </p>
      </div>
      <div class="head-actions">
        <el-button :icon="Refresh" :loading="loading || refreshing" @click="loadData(true)">
          {{ t('刷新') }}
        </el-button>
        <el-button v-if="canManage" type="primary" :icon="Plus" data-testid="notify-add" @click="openCreate">
          {{ t('新增渠道') }}
        </el-button>
      </div>
    </div>

    <section class="notify-banner app-card app-card--content" role="note">
      <div class="notify-banner__icon" aria-hidden="true">
        <el-icon :size="18"><Lock /></el-icon>
      </div>
      <div>
        <p class="notify-banner__title">{{ t('监控告警通知渠道') }}</p>
        <p class="notify-banner__text">
          {{
            t(
              '这里的渠道用于 Prometheus / Alertmanager 监控告警推送；验证码、找回密码等邮件通知仍由「系统配置」中的 SMTP 设置管理。'
            )
          }}
        </p>
        <p class="notify-banner__text">
          {{ t('渠道凭据会加密保存，页面与审计日志只显示 ******；保存后可立即发送测试消息。') }}
        </p>
      </div>
    </section>

    <section class="app-card notify-list-card" aria-label="通知渠道列表">
      <!-- 桌面端表格 -->
      <div v-if="!isMobile" class="app-table-wrap dwz-silent" :class="{ 'is-loading': refreshing }">
        <TableSkeleton v-if="showSkeleton" :rows="4" :widths="skeletonWidths" />
        <span v-if="refreshing" class="dwz-silent__bar" aria-hidden="true" />
        <el-table v-show="!showSkeleton && rows.length > 0" :data="rows" row-key="id" stripe>
          <el-table-column :label="t('渠道名称')" min-width="180">
            <template #default="{ row }">
              <span class="channel-name" :data-testid="`notify-name-${row.id}`">{{ row.name }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="t('渠道类型')" width="170">
            <template #default="{ row }">
              <el-tag class="type-tag" effect="plain" round size="small">{{ typeLabel(row.type) }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="t('状态')" width="150">
            <template #default="{ row }">
              <div class="switch-cell">
                <el-switch
                  v-model="row.enabled"
                  :loading="togglingId === row.id"
                  :disabled="!canManage || (togglingId !== null && togglingId !== row.id)"
                  :class="`notify-switch-${row.id}`"
                  :aria-label="t('启用或停用渠道 {name}', { name: row.name })"
                  @change="() => handleToggle(row as NotificationChannel)"
                />
                <span class="switch-label">{{ row.enabled ? t('已启用') : t('已停用') }}</span>
              </div>
            </template>
          </el-table-column>
          <el-table-column :label="t('更新时间')" width="170">
            <template #default="{ row }">
              <span class="mono time-cell">{{ dayjs(row.updated_at).format('YYYY-MM-DD HH:mm') }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="t('操作')" min-width="230">
            <template #default="{ row }">
              <div v-if="canManage" class="op-row">
                <el-button
                  link
                  type="primary"
                  :icon="Promotion"
                  :loading="testingId === row.id"
                  :disabled="testingId !== null && testingId !== row.id"
                  :data-testid="`notify-test-${row.id}`"
                  @click="handleTest(row as NotificationChannel)"
                >
                  {{ t('测试发送') }}
                </el-button>
                <el-button
                  link
                  type="primary"
                  :icon="Edit"
                  :data-testid="`notify-edit-${row.id}`"
                  @click="openEdit(row as NotificationChannel)"
                >
                  {{ t('编辑') }}
                </el-button>
                <el-button
                  link
                  type="danger"
                  :icon="Delete"
                  :data-testid="`notify-delete-${row.id}`"
                  @click="handleRemove(row as NotificationChannel)"
                >
                  {{ t('删除') }}
                </el-button>
              </div>
              <span v-else class="readonly-hint">{{ t('仅查看') }}</span>
            </template>
          </el-table-column>
        </el-table>
        <el-empty v-if="!showSkeleton && initialized && rows.length === 0" :description="t('还没有通知渠道')">
          <p class="empty-hint">
            {{ t('添加渠道后，监控告警会推送到你选择的企业微信、钉钉、飞书、Telegram、WxPusher 或自定义 Webhook。') }}
          </p>
          <el-button v-if="canManage" type="primary" :icon="Plus" @click="openCreate">
            {{ t('新增渠道') }}
          </el-button>
        </el-empty>
      </div>

      <!-- 移动端卡片（≤640px） -->
      <div v-if="isMobile" class="mobile-cards notify-mobile" aria-label="通知渠道卡片列表">
        <TableSkeleton v-if="showSkeleton" :rows="3" :widths="['100%']" />
        <template v-else>
          <div v-for="row in rows" :key="row.id" class="mobile-card notify-card" :data-testid="`notify-card-${row.id}`">
            <div class="mobile-card__head">
              <span class="mobile-card__title">{{ row.name }}</span>
              <span class="spacer"></span>
              <el-tag class="type-tag" effect="plain" round size="small">{{ typeLabel(row.type) }}</el-tag>
            </div>
            <div class="mobile-card__meta notify-card__meta">
              <div class="switch-cell">
                <el-switch
                  v-model="row.enabled"
                  :loading="togglingId === row.id"
                  :disabled="!canManage || (togglingId !== null && togglingId !== row.id)"
                  class="notify-switch-mobile"
                  :aria-label="t('启用或停用渠道 {name}', { name: row.name })"
                  @change="() => handleToggle(row)"
                />
                <span class="switch-label">{{ row.enabled ? t('已启用') : t('已停用') }}</span>
              </div>
              <span class="mono time-cell">{{ dayjs(row.updated_at).format('YYYY-MM-DD HH:mm') }}</span>
            </div>
            <div v-if="canManage" class="mobile-card__ops">
              <el-button
                size="small"
                :icon="Promotion"
                :loading="testingId === row.id"
                :disabled="testingId !== null && testingId !== row.id"
                :data-testid="`notify-test-${row.id}`"
                @click="handleTest(row)"
              >
                {{ t('测试发送') }}
              </el-button>
              <el-button size="small" :icon="Edit" :data-testid="`notify-edit-${row.id}`" @click="openEdit(row)">
                {{ t('编辑') }}
              </el-button>
              <el-button
                size="small"
                type="danger"
                plain
                :icon="Delete"
                :data-testid="`notify-delete-${row.id}`"
                @click="handleRemove(row)"
              >
                {{ t('删除') }}
              </el-button>
            </div>
          </div>
          <el-empty v-if="initialized && rows.length === 0" :description="t('还没有通知渠道')">
            <p class="empty-hint">
              {{ t('添加渠道后，监控告警会推送到你选择的企业微信、钉钉、飞书、Telegram、WxPusher 或自定义 Webhook。') }}
            </p>
            <el-button v-if="canManage" type="primary" :icon="Plus" @click="openCreate">
              {{ t('新增渠道') }}
            </el-button>
          </el-empty>
        </template>
      </div>
    </section>

    <!-- 告警网关接入（仅可写管理员可见） -->
    <section v-if="canManage" class="notify-gateway app-card app-card--content">
      <button
        type="button"
        class="notify-gateway__toggle"
        :aria-expanded="gatewayOpen"
        data-testid="notify-gateway-toggle"
        @click="gatewayOpen = !gatewayOpen"
      >
        <span class="notify-gateway__title">
          <el-icon><Setting /></el-icon>
          {{ t('告警网关接入（运维）') }}
        </span>
        <span class="notify-gateway__chevron">{{ gatewayOpen ? t('收起') : t('展开') }}</span>
      </button>
      <div v-if="gatewayOpen" class="notify-gateway__body">
        <p class="notify-gateway__desc">
          {{
            t(
              '本地告警网关（Alertmanager → dwz-alert-gateway）使用下方令牌从本页拉取已启用渠道；后台不可用或重启期间，网关会使用最近一次缓存继续发送告警。'
            )
          }}
        </p>
        <div class="notify-gateway__actions">
          <el-button
            type="primary"
            plain
            :icon="Key"
            :loading="gatewayTokenLoading"
            data-testid="notify-gateway-token-btn"
            @click="loadGatewayToken"
          >
            {{ gatewayToken ? t('重新获取令牌') : t('获取接入令牌') }}
          </el-button>
          <el-button
            v-if="gatewayToken"
            :icon="DocumentCopy"
            data-testid="notify-gateway-copy-token"
            @click="copyGatewayToken"
          >
            {{ t('复制令牌') }}
          </el-button>
          <el-button
            v-if="gatewayToken"
            :icon="DocumentCopy"
            data-testid="notify-gateway-copy-env"
            @click="copyGatewayEnv"
          >
            {{ t('复制接入配置') }}
          </el-button>
        </div>
        <p v-if="gatewayError" class="notify-gateway__error" role="alert">{{ gatewayError }}</p>
        <template v-if="gatewayToken">
          <div class="notify-gateway__field">
            <span class="notify-gateway__label">{{ t('配置接口') }}</span>
            <code class="mono notify-gateway__code" data-testid="notify-gateway-path">{{ gatewayEndpoint }}</code>
          </div>
          <div class="notify-gateway__field">
            <span class="notify-gateway__label">{{ t('接入令牌') }}</span>
            <code class="mono notify-gateway__code notify-gateway__code--token" data-testid="notify-gateway-token">{{
              gatewayToken
            }}</code>
          </div>
          <div class="notify-gateway__field">
            <span class="notify-gateway__label">{{ t('写入服务器告警网关环境文件') }}</span>
            <pre class="notify-gateway__snippet"><code>{{ gatewayEnvSnippet }}</code></pre>
          </div>
          <p class="notify-gateway__hint">
            {{
              t(
                '将以上内容写入服务器 /data/dwz/monitoring/alert_gateway.env（权限 600），然后执行 systemctl restart dwz-alert-gateway.service。令牌可用于读取全部已启用渠道的凭据，请勿泄露；轮换 jwt.member_secret 后需重新获取。'
              )
            }}
          </p>
        </template>
        <p v-else-if="!gatewayTokenLoading" class="notify-gateway__hint">
          {{ t('首次接入需获取令牌并写入服务器；已接入的网关无需重复操作。') }}
        </p>
      </div>
    </section>

    <!-- 新增 / 编辑弹窗 -->
    <el-dialog
      v-model="dialogVisible"
      :title="dialogTitle"
      :width="isMobile ? '92vw' : '640px'"
      class="notify-dialog"
      :close-on-click-modal="false"
      append-to-body
      destroy-on-close
    >
      <el-form :model="form" label-position="top" @submit.prevent>
        <div class="notify-form-grid">
          <el-form-item :label="t('渠道名称')" class="notify-form-full">
            <el-input
              v-model="form.name"
              :placeholder="t('如：运维告警群')"
              maxlength="64"
              show-word-limit
              data-testid="notify-form-name"
            />
            <p class="field-hint">{{ t('用于在列表中识别，不会发送给接收端。') }}</p>
          </el-form-item>
          <el-form-item :label="t('渠道类型')">
            <el-select
              v-model="form.type"
              :disabled="editingId !== null"
              class="u-w-full"
              data-testid="notify-form-type"
            >
              <el-option v-for="opt in typeOptions" :key="opt.value" :label="opt.label" :value="opt.value" />
            </el-select>
            <p class="field-hint">{{ currentTypeHint }}</p>
          </el-form-item>
          <el-form-item :label="t('启用此渠道')">
            <div class="switch-row">
              <el-switch v-model="form.enabled" data-testid="notify-form-enabled" />
              <span class="field-inline-hint">
                {{ form.enabled ? t('保存后立即参与告警推送') : t('保存后暂不推送，可随时启用') }}
              </span>
            </div>
          </el-form-item>
        </div>

        <p v-if="editingId !== null" class="form-notice">
          {{ t('已保存的凭据会脱敏为 ******；保持 ****** 或留空表示不修改。渠道类型创建后不可修改。') }}
        </p>

        <!-- 企业微信 -->
        <template v-if="form.type === 'wecom'">
          <el-form-item :label="t('企业微信 Webhook 地址')">
            <el-input
              v-model="form.url"
              class="mono"
              autocomplete="off"
              spellcheck="false"
              :placeholder="t('https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...')"
              data-testid="notify-form-url"
            />
            <p class="field-hint">
              {{ t('在群聊「群机器人」中添加机器人后复制 Webhook 地址；群机器人安全关键词可设为 DWZ。') }}
            </p>
          </el-form-item>
        </template>

        <!-- 钉钉 -->
        <template v-else-if="form.type === 'dingtalk'">
          <el-form-item :label="t('钉钉 Webhook 地址')">
            <el-input
              v-model="form.url"
              class="mono"
              autocomplete="off"
              spellcheck="false"
              :placeholder="t('https://oapi.dingtalk.com/robot/send?access_token=...')"
              data-testid="notify-form-url"
            />
            <p class="field-hint">
              {{ t('在群设置「智能群助手」中添加机器人后复制 Webhook 地址；安全设置可选择自定义关键词 DWZ。') }}
            </p>
          </el-form-item>
          <el-form-item :label="t('@ 全体成员')">
            <div class="switch-row">
              <el-switch v-model="form.at_all" data-testid="notify-form-at-all" />
              <span class="field-inline-hint">{{ t('开启后消息会 @ 群内所有成员') }}</span>
            </div>
          </el-form-item>
          <el-form-item :label="t('@ 指定手机号（可选）')">
            <el-input
              v-model="form.at_mobiles"
              :placeholder="t('多个手机号用逗号或空格分隔，例如 13800000000, 13900000000')"
              data-testid="notify-form-at-mobiles"
            />
            <p class="field-hint">{{ t('最多 20 个手机号；留空表示不单独 @ 指定成员。') }}</p>
          </el-form-item>
        </template>

        <!-- 飞书 -->
        <template v-else-if="form.type === 'feishu'">
          <el-form-item :label="t('飞书 Webhook 地址')">
            <el-input
              v-model="form.url"
              class="mono"
              autocomplete="off"
              spellcheck="false"
              :placeholder="t('https://open.feishu.cn/open-apis/bot/v2/hook/...')"
              data-testid="notify-form-url"
            />
            <p class="field-hint">
              {{ t('在群设置「群机器人」中添加自定义机器人后复制 Webhook 地址；安全关键词可设为 DWZ。') }}
            </p>
          </el-form-item>
          <el-form-item :label="t('@ 全体成员')">
            <div class="switch-row">
              <el-switch v-model="form.at_all" data-testid="notify-form-at-all" />
              <span class="field-inline-hint">{{ t('开启后消息会 @ 群内所有成员') }}</span>
            </div>
          </el-form-item>
        </template>

        <!-- Telegram -->
        <template v-else-if="form.type === 'telegram'">
          <el-form-item :label="t('Telegram Bot Token')">
            <el-input
              v-model="form.bot_token"
              type="password"
              show-password
              class="mono"
              autocomplete="new-password"
              spellcheck="false"
              :placeholder="t('从 @BotFather 获取，例如 123456789:AA...')"
              data-testid="notify-form-bot-token"
            />
            <p class="field-hint">{{ t('保存后会脱敏显示；Bot 需要能向目标群组或频道发送消息。') }}</p>
          </el-form-item>
          <div class="notify-form-grid">
            <el-form-item :label="t('Telegram Chat ID')">
              <el-input
                v-model="form.chat_id"
                class="mono"
                autocomplete="off"
                :placeholder="t('例如 -1001234567890')"
                data-testid="notify-form-chat-id"
              />
            </el-form-item>
            <el-form-item :label="t('Topic ID（可选）')">
              <el-input-number
                v-model="form.topic_id"
                :min="0"
                :controls="false"
                placeholder="0"
                class="u-w-full"
                data-testid="notify-form-topic-id"
              />
              <p class="field-hint">{{ t('群组话题（Forum Topic）的 ID；留空或 0 表示发送到群组默认位置。') }}</p>
            </el-form-item>
          </div>
        </template>

        <!-- WxPusher -->
        <template v-else-if="form.type === 'wxpusher'">
          <el-form-item :label="t('WxPusher AppToken')">
            <el-input
              v-model="form.app_token"
              type="password"
              show-password
              class="mono"
              autocomplete="new-password"
              spellcheck="false"
              :placeholder="t('从 WxPusher 应用管理获取，例如 AT_...')"
              data-testid="notify-form-app-token"
            />
            <p class="field-hint">{{ t('保存后会脱敏显示。') }}</p>
          </el-form-item>
          <el-form-item :label="t('接收人 UID（可选）')">
            <el-input
              v-model="form.uids"
              :placeholder="t('多个 UID 用逗号或空格分隔，例如 UID_xxx, UID_yyy')"
              data-testid="notify-form-uids"
            />
            <p class="field-hint">{{ t('与 Topic ID 至少填写一项；最多 100 个。') }}</p>
          </el-form-item>
          <el-form-item :label="t('Topic ID（可选）')">
            <el-input
              v-model="form.topic_ids"
              :placeholder="t('多个 Topic ID 用逗号或空格分隔')"
              data-testid="notify-form-topic-ids"
            />
            <p class="field-hint">{{ t('填写 Topic ID 后会向对应主题推送，无需再填 UID。') }}</p>
          </el-form-item>
        </template>

        <!-- 自定义 Webhook -->
        <template v-else-if="form.type === 'webhook'">
          <el-form-item :label="t('Webhook 地址')">
            <el-input
              v-model="form.url"
              class="mono"
              autocomplete="off"
              spellcheck="false"
              :placeholder="t('https://example.com/dwz-alerts')"
              data-testid="notify-form-url"
            />
          </el-form-item>
          <div class="notify-form-grid">
            <el-form-item :label="t('请求方式')">
              <el-select v-model="form.method" class="u-w-full" data-testid="notify-form-method">
                <el-option label="POST" value="POST" />
                <el-option label="PUT" value="PUT" />
                <el-option label="GET" value="GET" />
              </el-select>
            </el-form-item>
            <el-form-item v-if="form.method !== 'GET'" :label="t('Content-Type')">
              <el-input
                v-model="form.content_type"
                class="mono"
                autocomplete="off"
                :placeholder="t('默认 application/json')"
                data-testid="notify-form-content-type"
              />
            </el-form-item>
          </div>
          <p v-if="form.method === 'GET'" class="form-notice">
            {{ t('GET 请求会把 title、content、status 作为查询参数发送，不发送请求体。') }}
          </p>
          <el-form-item :label="t('请求头（可选）')">
            <el-input
              v-model="form.headers"
              type="textarea"
              :rows="3"
              class="mono"
              :placeholder="t('每行一个，格式为「名称: 值」，例如 Authorization: Bearer ...')"
              data-testid="notify-form-headers"
            />
            <p class="field-hint">
              {{ t('Authorization、Cookie、Token、API Key 等敏感请求头的值会在保存后脱敏；保持 ****** 表示不修改。') }}
            </p>
          </el-form-item>
          <el-form-item v-if="form.method !== 'GET'" :label="t('请求体模板（可选）')">
            <el-input
              v-model="form.body_template"
              type="textarea"
              :rows="3"
              class="mono"
              :placeholder="bodyTemplatePlaceholder"
              data-testid="notify-form-body-template"
            />
            <p class="field-hint">
              {{ t('支持占位符 {title}、{content}、{status}，值会自动做 JSON 字符串转义；留空发送默认 JSON 结构。') }}
            </p>
          </el-form-item>
        </template>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">{{ t('取消') }}</el-button>
        <el-button
          :loading="saving && saveIntent === 'save'"
          :disabled="saving"
          data-testid="notify-save"
          @click="handleSubmit(false)"
        >
          {{ t('保存') }}
        </el-button>
        <el-button
          type="primary"
          :loading="saving && saveIntent === 'test'"
          :disabled="saving"
          data-testid="notify-save-test"
          @click="handleSubmit(true)"
        >
          {{ t('保存并测试') }}
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.notify-banner {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  margin-bottom: 16px;
  background: var(--dwz-brand-soft);
  border-color: transparent;
}

.notify-banner__icon {
  display: grid;
  place-items: center;
  flex: none;
  width: 34px;
  height: 34px;
  border-radius: 9px;
  color: var(--dwz-petrol-strong);
  background: var(--dwz-surface);
}

.notify-banner__title {
  margin: 0 0 4px;
  font-size: 14px;
  font-weight: 700;
  color: var(--dwz-ink);
}

.notify-banner__text {
  margin: 2px 0;
  font-size: 12.5px;
  line-height: 1.65;
  color: var(--dwz-text-dim-strong);
}

.notify-list-card {
  overflow: hidden;
}

.channel-name {
  font-weight: 700;
  color: var(--dwz-ink);
}

.type-tag {
  color: var(--dwz-petrol-strong);
  background: var(--dwz-brand-soft);
  border-color: transparent;
  font-weight: 600;
}

.switch-cell {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.switch-label {
  font-size: 12.5px;
  color: var(--dwz-text-dim-strong);
  white-space: nowrap;
}

.op-row {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 2px 6px;
}

.op-row .el-button + .el-button {
  margin-left: 0;
}

.time-cell {
  font-size: 12px;
  color: var(--dwz-text-dim-strong);
}

.readonly-hint {
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.empty-hint {
  max-width: 460px;
  margin: 0 auto 14px;
  font-size: 12.5px;
  line-height: 1.65;
  color: var(--dwz-text-dim-strong);
  text-align: center;
}

.notify-gateway {
  margin-top: 16px;
}

.notify-gateway__toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--dwz-ink);
  font: inherit;
  cursor: pointer;
  text-align: left;
}

.notify-gateway__toggle:focus-visible {
  outline: 2px solid var(--dwz-petrol);
  outline-offset: 3px;
  border-radius: 6px;
}

.notify-gateway__title {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
  font-weight: 700;
}

.notify-gateway__chevron {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--dwz-petrol-strong);
}

.notify-gateway__body {
  margin-top: 14px;
  padding-top: 14px;
  border-top: 1px dashed var(--dwz-line);
}

.notify-gateway__desc,
.notify-gateway__hint {
  margin: 0 0 12px;
  font-size: 12.5px;
  line-height: 1.7;
  color: var(--dwz-text-dim-strong);
}

.notify-gateway__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
}

.notify-gateway__actions .el-button {
  margin-left: 0;
}

.notify-gateway__field {
  display: grid;
  gap: 6px;
  margin-bottom: 12px;
}

.notify-gateway__label {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--dwz-text-dim-strong);
}

.notify-gateway__code,
.notify-gateway__snippet {
  display: block;
  margin: 0;
  padding: 10px 12px;
  border: 1px solid var(--dwz-line);
  border-radius: 8px;
  background: var(--dwz-surface-2);
  color: var(--dwz-text);
  font-size: 12px;
  line-height: 1.6;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}

.notify-gateway__error {
  margin: 0 0 10px;
  font-size: 12.5px;
  color: var(--dwz-bad);
}

.notify-form-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 16px;
}

.notify-form-full {
  grid-column: 1 / -1;
}

.switch-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-height: 32px;
}

.field-hint {
  margin: 5px 0 0;
  font-size: 12px;
  line-height: 1.55;
  color: var(--dwz-text-dim);
}

.field-inline-hint {
  font-size: 12px;
  line-height: 1.5;
  color: var(--dwz-text-dim);
}

.form-notice {
  margin: 0 0 14px;
  padding: 9px 12px;
  border-radius: 8px;
  background: var(--dwz-surface-2);
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--dwz-text-dim-strong);
}

.notify-mobile {
  padding-top: 10px;
}

.notify-card {
  display: grid;
  gap: 8px;
}

.notify-card__meta {
  justify-content: space-between;
  gap: 8px;
}

.notify-mobile :deep(.el-empty) {
  padding: 18px 0 8px;
}

@media (max-width: 640px) {
  .notify-banner {
    padding: 12px;
  }

  .notify-form-grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .notify-gateway__actions .el-button {
    flex: 1 1 auto;
  }

  .notify-card__meta {
    flex-wrap: wrap;
  }
}
</style>

<style>
/* 弹窗挂载到 body，无法用 scoped 选择器命中；统一限制高度避免长表单溢出视口。 */
.notify-dialog .el-dialog__body {
  max-height: calc(100vh - 220px);
  overflow-y: auto;
  padding-top: 8px;
}
</style>
