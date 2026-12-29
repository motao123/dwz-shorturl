<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { confirmDanger } from '@/utils/confirm'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import { Plus, Delete, Refresh, Promotion, Key, ArrowDown } from '@element-plus/icons-vue'
import dayjs from 'dayjs'
import { useRoute, useRouter } from 'vue-router'
import WebhookDeliveryList from './WebhookDeliveryList.vue'
import WebhookJobList from './WebhookJobList.vue'
import {
  listWebhooks,
  createWebhook,
  removeWebhook,
  pingWebhook,
  rotateWebhookSecret,
  WEBHOOK_EVENTS,
  type WebhookSub
} from '@/api/webhooks'
import TableSkeleton from '@/components/TableSkeleton.vue'
import { useResponsive } from '@/composables/useResponsive'

const { isMobile } = useResponsive()
const pinging = ref(false)

const route = useRoute()
const router = useRouter()
const activeTab = ref(
  ['subs', 'deliveries', 'jobs'].includes(String(route.query.tab || '')) ? String(route.query.tab) : 'subs'
)

const loading = ref(false)
const refreshing = ref(false)
const initialized = ref(false)
const rows = ref<WebhookSub[]>([])

/** 骨架列宽与真实列（名称 / 回调 URL / 事件 / 创建时间 / 操作）对齐 */
const skeletonWidths = ['minmax(120px, 1fr)', 'minmax(220px, 2fr)', '150px', '140px', '140px']
const skeletonRows = 5
const showSkeleton = computed(() => loading.value && !initialized.value)
const isBusy = computed(() => loading.value || refreshing.value)

const dialogVisible = ref(false)
const creating = ref(false)
const formRef = ref()
const form = reactive({
  name: '',
  url: '',
  events: ['link.created'] as string[],
  secret: ''
})

const rules = {
  name: [{ required: true, message: '请输入名称', trigger: 'blur' }],
  url: [
    { required: true, message: '请输入回调 URL', trigger: 'blur' },
    { type: 'url' as const, message: 'URL 格式不正确', trigger: 'blur' }
  ],
  events: [{ required: true, message: '请选择事件', trigger: 'change' }]
}

/**
 * 加载 Webhook 订阅列表。
 * @param silent 静默模式：已有数据时不再遮罩整表（手动刷新 / 增删后刷新）
 */
async function loadData(silent = initialized.value) {
  if (silent) {
    refreshing.value = true
  } else {
    loading.value = true
  }
  try {
    const res = await listWebhooks()
    rows.value = Array.isArray(res) ? res : []
    initialized.value = true
  } catch (err) {
    if (!silent) {
      rows.value = []
    }
    ElMessage.error(err instanceof Error ? err.message : '加载 Webhook 失败')
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

function openCreate() {
  Object.assign(form, { name: '', url: '', events: ['link.created'], secret: '' })
  dialogVisible.value = true
}

/**
 * 顶栏「新建 → 新建 Webhook」会跳到 /webhooks?new=1：
 * 自动打开新建弹窗并清理地址栏的 new 参数（保留 tab 等其它 query）。
 */
function consumeNewQuery() {
  if (route.query.new !== '1') return
  openCreate()
  const query = { ...route.query }
  delete query.new
  void router.replace({ path: route.path, query, hash: route.hash })
}

watch(() => route.query.new, consumeNewQuery, { immediate: true })

async function handleSubmit() {
  if (!formRef.value) return
  try {
    await formRef.value.validate()
  } catch {
    return
  }
  creating.value = true
  try {
    await createWebhook({
      name: form.name.trim(),
      url: form.url.trim(),
      events: form.events,
      secret: form.secret.trim() || undefined
    })
    ElMessage.success('Webhook 已创建')
    dialogVisible.value = false
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '创建失败')
  } finally {
    creating.value = false
  }
}

async function handlePing(row: WebhookSub) {
  pinging.value = true
  try {
    const d = await pingWebhook(row.id)
    if (d.success === 1) {
      ElMessage.success('测试成功：已收到 200 响应')
    } else {
      ElMessage.warning(`测试失败：HTTP ${d.response_status || '无响应'}（已记录投递 #${d.id}）`)
    }
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '测试失败')
  } finally {
    pinging.value = false
  }
}

async function handleRotateSecret(row: WebhookSub) {
  try {
    await confirmDanger(
      `确定轮换 Webhook「${row.name}」的签名密钥吗？轮换后旧密钥立即失效，接收端需要同步更新为新密钥，此操作不可撤销。`,
      '轮换签名密钥确认',
      { confirmButtonText: '确认轮换' }
    )
  } catch {
    return
  }
  try {
    const res = await rotateWebhookSecret(row.id)
    await ElMessageBox.alert(`新签名密钥（仅展示一次，请立即保存）：\n${res.secret}`, '签名密钥已轮换', {
      confirmButtonText: '我已保存',
      type: 'success'
    })
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '轮换失败')
  }
}

async function handleRemove(row: WebhookSub) {
  try {
    await confirmDanger(
      `确定删除 Webhook「${row.name}」吗？删除后不再接收事件通知，且此操作不可撤销。`,
      '删除 Webhook 确认',
      { confirmButtonText: '删除 Webhook' }
    )
  } catch {
    return
  }
  try {
    await removeWebhook(row.id)
    ElMessage.success('已删除')
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '删除失败')
  }
}

/** 行内「更多」菜单：桌面与移动端共用，复用原测试/轮换/删除逻辑。 */
function handleWebhookCommand(command: string, row: WebhookSub) {
  if (command === 'rotate') void handleRotateSecret(row)
  else if (command === 'remove') void handleRemove(row)
}

function eventLabel(v: string): string {
  return WEBHOOK_EVENTS.find((e) => e.value === v)?.label ?? v
}

onMounted(() => loadData(false))
</script>

<template>
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">Webhook</h1>
        <p class="app-page__desc">
          事件先持久化进投递队列再由后台异步投递（重启/多实例不丢），支持签名、退避重试与失败任务手动重试
        </p>
      </div>
      <div class="head-actions">
        <el-button :icon="Refresh" :loading="isBusy" @click="loadData()">刷新</el-button>
        <el-button type="primary" :icon="Plus" @click="openCreate">新建 Webhook</el-button>
      </div>
    </div>

    <el-tabs v-model="activeTab" class="app-tabs">
      <el-tab-pane label="订阅列表" name="subs">
        <section class="app-card">
          <div v-if="!isMobile" class="app-table-wrap dwz-silent" :class="{ 'is-loading': showSkeleton }">
            <TableSkeleton v-if="showSkeleton" :rows="skeletonRows" :widths="skeletonWidths" />
            <span v-if="refreshing" class="dwz-silent__bar" aria-hidden="true" />
            <el-table v-show="!showSkeleton" :data="rows" row-key="id" stripe>
              <el-table-column prop="name" label="名称" min-width="140" />
              <el-table-column prop="url" label="回调 URL" min-width="260">
                <template #default="{ row }">
                  <span class="mono">{{ row.url }}</span>
                </template>
              </el-table-column>
              <el-table-column label="事件" min-width="180">
                <template #default="{ row }">
                  <el-tag v-for="e in row.events" :key="e" size="small" effect="plain" round class="evt">
                    {{ eventLabel(e) }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column label="创建时间" width="170">
                <template #default="{ row }">
                  <span class="mono">{{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm') }}</span>
                </template>
              </el-table-column>
              <el-table-column label="操作" width="140" fixed="right" align="center">
                <template #default="{ row }">
                  <div class="ops">
                    <el-button
                      size="small"
                      aria-label="测试 Ping"
                      :disabled="pinging"
                      :icon="Promotion"
                      @click="handlePing(row as WebhookSub)"
                      >测试</el-button
                    >
                    <el-dropdown
                      trigger="click"
                      @command="(cmd: string) => handleWebhookCommand(cmd, row as WebhookSub)"
                    >
                      <el-button size="small" class="more-btn" aria-label="更多操作">
                        更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                      </el-button>
                      <template #dropdown>
                        <el-dropdown-menu>
                          <el-dropdown-item command="rotate" :icon="Key">轮换签名密钥</el-dropdown-item>
                          <el-dropdown-item divided command="remove" :icon="Delete" class="menu-danger"
                            >删除</el-dropdown-item
                          >
                        </el-dropdown-menu>
                      </template>
                    </el-dropdown>
                  </div>
                </template>
              </el-table-column>
              <template #empty>
                <el-empty description="暂无 Webhook，点击右上角创建" />
              </template>
            </el-table>
          </div>

          <!-- 移动端卡片（≤640px）：回调 URL、事件与全部操作 -->
          <div v-if="isMobile" class="mobile-cards webhook-mobile" aria-label="Webhook 卡片列表">
            <TableSkeleton v-if="showSkeleton" :rows="3" :widths="['100%']" />
            <template v-else>
              <div v-for="row in rows" :key="row.id" class="mobile-card webhook-card">
                <div class="mobile-card__head">
                  <span class="mobile-card__title">{{ row.name }}</span>
                  <span class="spacer"></span>
                  <span class="mono row-sub">{{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm') }}</span>
                </div>
                <div class="mobile-card__url mono">{{ row.url }}</div>
                <div class="mobile-card__meta">
                  <el-tag v-for="e in row.events" :key="e" size="small" effect="plain" round>{{
                    eventLabel(e)
                  }}</el-tag>
                </div>
                <div class="mobile-card__ops">
                  <el-button size="small" :icon="Promotion" :disabled="pinging" @click="handlePing(row as WebhookSub)"
                    >测试</el-button
                  >
                  <el-dropdown trigger="click" @command="(cmd: string) => handleWebhookCommand(cmd, row as WebhookSub)">
                    <el-button size="small" class="more-btn" aria-label="更多操作">
                      更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                    </el-button>
                    <template #dropdown>
                      <el-dropdown-menu>
                        <el-dropdown-item command="rotate" :icon="Key">轮换签名密钥</el-dropdown-item>
                        <el-dropdown-item divided command="remove" :icon="Delete" class="menu-danger"
                          >删除</el-dropdown-item
                        >
                      </el-dropdown-menu>
                    </template>
                  </el-dropdown>
                </div>
              </div>
              <el-empty v-if="!loading && !refreshing && !rows.length" description="暂无 Webhook，点击右上角创建" />
            </template>
          </div>
        </section>
      </el-tab-pane>
      <el-tab-pane label="投递记录" name="deliveries">
        <WebhookDeliveryList />
      </el-tab-pane>
      <el-tab-pane label="投递队列" name="jobs">
        <WebhookJobList />
      </el-tab-pane>
    </el-tabs>

    <el-dialog v-model="dialogVisible" title="新建 Webhook" width="520px" :close-on-click-modal="false">
      <el-form ref="formRef" :model="form" :rules="rules" label-position="top">
        <el-form-item label="名称" prop="name">
          <el-input v-model="form.name" placeholder="如：通知服务" />
        </el-form-item>
        <el-form-item label="回调 URL" prop="url">
          <el-input v-model="form.url" placeholder="https://example.com/webhook" class="mono" />
        </el-form-item>
        <el-form-item label="事件" prop="events">
          <el-checkbox-group v-model="form.events">
            <el-checkbox v-for="e in WEBHOOK_EVENTS" :key="e.value" :value="e.value">
              {{ e.label }}
            </el-checkbox>
          </el-checkbox-group>
        </el-form-item>
        <el-form-item label="签名密钥（可选）">
          <el-input v-model="form.secret" placeholder="用于 HMAC-SHA256 签名验证" class="mono" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="creating" @click="handleSubmit">创建</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.app-tabs {
  margin-top: 4px;
}

.app-tabs :deep(.el-tabs__header) {
  margin-bottom: 16px;
}

.evt {
  margin-right: 6px;
}

.op-row {
  display: inline-flex;
  gap: 6px;
}

.ops {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  justify-content: center;
}

.more-btn {
  margin-left: 0;
}

.el-dropdown-menu__item.menu-danger:not(.is-disabled),
.el-dropdown-menu__item.menu-danger:not(.is-disabled):hover {
  color: var(--dwz-bad);
}

.mini-btn {
  display: inline-grid;
  place-items: center;
  width: 26px;
  height: 26px;
  border: 1px solid var(--dwz-line);
  border-radius: 7px;
  background: var(--el-bg-color);
  color: var(--dwz-text-dim);
  cursor: pointer;
  transition: all 0.15s ease;
}

.mini-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.mini-btn:hover:not(:disabled) {
  color: var(--dwz-petrol);
  border-color: var(--dwz-petrol);
  box-shadow: 0 3px 8px rgba(21, 94, 239, 0.14);
}

.mini-btn--danger:hover {
  color: var(--dwz-bad);
  border-color: var(--dwz-bad);
  box-shadow: 0 3px 8px rgba(220, 38, 38, 0.14);
}
</style>
