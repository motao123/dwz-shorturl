<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { confirmDanger } from '@/utils/confirm'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import {
  Plus,
  DocumentCopy,
  CircleClose,
  DataLine,
  WarningFilled,
  Location,
  Refresh,
  Document,
  ArrowDown
} from '@element-plus/icons-vue'
import dayjs from 'dayjs'
import { useRouter } from 'vue-router'
import { t } from '@/i18n'
import {
  listApiKeys,
  createApiKey,
  revokeApiKey,
  rotateApiKey,
  updateApiKeyIPs,
  getApiKeyStats,
  type ApiKey,
  type ApiKeyStats
} from '@/api/api-keys'
import TableSkeleton from '@/components/TableSkeleton.vue'
import { useResponsive } from '@/composables/useResponsive'
import { API_KEY_STATUS } from '@/utils/constants'
import { copyText } from '@/utils/clipboard'

const { isCompact, isNarrow } = useResponsive()
const router = useRouter()
const loading = ref(false)
/** 首次加载是否完成：首屏骨架 → 内容，此后翻页不再整表遮罩（见 DESIGN.md 加载态规范） */
const initialized = ref(false)
const showSkeleton = computed(() => loading.value && !initialized.value)
const skeletonWidths = computed(() =>
  isNarrow.value
    ? ['minmax(150px, 1fr)', '148px', 'minmax(130px, 1fr)', '120px', '108px', '84px', '160px']
    : ['minmax(150px, 1fr)', '148px', 'minmax(130px, 1fr)', '120px', '150px', '108px', '84px', '160px']
)
const rows = ref<ApiKey[]>([])
const total = ref(0)
const query = reactive({ page: 1, per_page: 20 })

/* ---------------- 创建 ---------------- */

const createVisible = ref(false)
const creating = ref(false)
const formRef = ref()
const form = reactive({
  name: '',
  rate_limit: 100,
  expires_days: null as number | null,
  // #42：密钥权限范围。此前表单根本不发这个字段，而后端也从不校验，
  // 于是"权限"这一栏在 UI 上不存在、在库里恒为空 —— 现在两端一起补齐。
  permissions: ['short_urls.create'] as string[],
  allowed_ips: ''
})

/* 可选权限范围。与后端 ApiKeyScope 一一对应（见 middleware/apikey.go）。 */
const scopeOptions = [
  { value: 'short_urls.create', label: '创建短链', hint: 'POST /public/api/short-urls 与 batch' },
  { value: 'short_urls.read', label: '查询短链', hint: 'GET /public/api/short-urls 与 /:uid' },
  { value: 'short_urls.update', label: '续期短链', hint: 'POST /public/api/short-urls/:uid/renew' },
  { value: 'short_urls.delete', label: '删除短链', hint: 'DELETE /public/api/short-urls/:uid' },
  { value: 'analytics.read', label: '读取统计数据', hint: 'GET /public/api/v1/analytics/*' },
  { value: '*', label: '全部权限', hint: '通配：等价于勾选所有当前与将来的范围' }
]

const rules = {
  name: [
    { required: true, message: '请输入密钥用途名称', trigger: 'blur' },
    { max: 64, message: '名称不能超过 64 个字符', trigger: 'blur' }
  ],
  rate_limit: [{ required: true, message: '请设置每分钟限额', trigger: 'blur' }],
  permissions: [
    {
      type: 'array',
      required: true,
      min: 1,
      message: '请至少选择一个权限范围（无权限的密钥无法调用任何接口）',
      trigger: 'change'
    }
  ]
}

/* 创建成功结果（明文仅展示一次） */
const resultVisible = ref(false)
const createdKey = ref('')
const createdName = ref('')

/* 统计弹窗 */
const statsVisible = ref(false)
const statsLoading = ref(false)
const statsData = ref<ApiKeyStats | null>(null)
const statsKeyName = ref('')

async function loadData() {
  loading.value = true
  try {
    const res = await listApiKeys({ ...query })
    if (Array.isArray(res)) {
      rows.value = res
      total.value = res.length
    } else {
      rows.value = res?.list ?? []
      total.value = res?.total ?? 0
    }
    initialized.value = true
  } catch (err) {
    rows.value = []
    total.value = 0
    ElMessage.error(err instanceof Error ? err.message : '加载密钥列表失败')
  } finally {
    loading.value = false
  }
}

function openCreate() {
  Object.assign(form, {
    name: '',
    rate_limit: 100,
    expires_days: null,
    permissions: ['short_urls.create'],
    allowed_ips: ''
  })
  createVisible.value = true
}

async function handleCreate() {
  if (!formRef.value) return
  try {
    await formRef.value.validate()
  } catch {
    return
  }
  creating.value = true
  try {
    const res = await createApiKey({
      name: form.name.trim(),
      rate_limit: Number(form.rate_limit),
      expires_days: form.expires_days,
      permissions: form.permissions,
      allowed_ips: form.allowed_ips.trim()
    })
    // 契约已统一到扁平结构（api_key/name）；兼容旧的 key/plain_text 嵌套返回，
    // 避免后端版本不一致时弹窗渲染 undefined、用户永远拿不到明文密钥。
    const legacy = res as unknown as { key?: { name?: string }; plain_text?: string }
    const plain = res.api_key || legacy.plain_text || ''
    if (!plain) {
      ElMessage.error('服务未返回密钥明文，请刷新页面后在「密钥列表」中重新创建')
      return
    }
    createdKey.value = plain
    createdName.value = res.name || legacy.key?.name || ''
    createVisible.value = false
    resultVisible.value = true
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '创建密钥失败')
  } finally {
    creating.value = false
  }
}

async function copyCreatedKey() {
  try {
    await copyText(createdKey.value)
    ElMessage.success('密钥已复制，请妥善保管')
  } catch {
    ElMessage.error('复制失败，请手动选择复制')
  }
}

async function handleRevoke(row: ApiKey) {
  try {
    await confirmDanger(
      `确定吊销密钥「${row.name}」吗？吊销后使用该密钥的所有 API 调用将立即失败，且不可恢复。`,
      '吊销密钥确认',
      { confirmButtonText: '吊销密钥' }
    )
  } catch {
    return
  }
  try {
    await revokeApiKey(row.id)
    ElMessage.success('密钥已吊销')
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '吊销失败')
  }
}

async function openStats(row: ApiKey) {
  statsKeyName.value = row.name
  statsData.value = null
  statsVisible.value = true
  statsLoading.value = true
  try {
    statsData.value = await getApiKeyStats(row.id)
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '加载密钥统计失败')
  } finally {
    statsLoading.value = false
  }
}

const statsMax = () => Math.max(1, ...(statsData.value?.recent?.map((r) => r.count) ?? [1]))

/** 轮换密钥：确认后旧密钥立即失效，新明文仅展示一次 */
async function handleRotate(row: ApiKey) {
  try {
    await confirmDanger(
      `确定轮换密钥「${row.name}」吗？旧密钥将立即失效，所有使用旧密钥的调用会返回 401，请准备好更新调用方。`,
      '轮换密钥确认',
      { confirmButtonText: '确认轮换' }
    )
  } catch {
    return
  }
  try {
    const res = await rotateApiKey(row.id)
    const legacy = res as unknown as { plain_text?: string }
    const plain = res.api_key || legacy.plain_text || ''
    if (!plain) {
      ElMessage.error('服务未返回新密钥明文，请重试')
      return
    }
    createdKey.value = plain
    createdName.value = res.name || row.name
    resultVisible.value = true
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '轮换失败')
  }
}

/** 编辑 IP 白名单 */
async function handleEditIPs(row: ApiKey) {
  let value: string
  try {
    const res = await ElMessageBox.prompt(
      '每行或用逗号分隔 IP / CIDR，例如 203.0.113.10, 10.0.0.0/24；留空表示不限制来源 IP。',
      `IP 白名单 · ${row.name}`,
      {
        confirmButtonText: '保存',
        cancelButtonText: '取消',
        inputPlaceholder: '留空 = 不限制',
        inputValue: row.allowed_ips || ''
      }
    )
    value = (res.value || '').trim()
  } catch {
    return
  }
  try {
    await updateApiKeyIPs(row.id, value)
    ElMessage.success('IP 白名单已更新')
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '更新失败（请检查 IP / CIDR 格式）')
  }
}

/** 行内「更多」菜单：桌面与移动端共用，复用原处理函数与二次确认。 */
function handleApiKeyCommand(command: string, row: ApiKey) {
  if (command === 'rotate') void handleRotate(row)
  else if (command === 'stats') void openStats(row)
  else if (command === 'revoke') void handleRevoke(row)
}

onMounted(loadData)
</script>

<template>
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">API 密钥</h1>
        <p class="app-page__desc">{{ t('共 {n} 个密钥 · 明文仅在创建时展示一次', { n: total }) }}</p>
      </div>
      <div class="head-actions">
        <el-button :icon="Document" @click="router.push('/api-docs')">API 文档</el-button>
        <el-button type="primary" :icon="Plus" @click="openCreate">创建密钥</el-button>
      </div>
    </div>

    <section class="app-card">
      <div v-if="!isCompact" class="app-table-wrap u-pt-16">
        <!-- 首屏骨架：尺寸与真实列对齐，避免 CLS -->
        <TableSkeleton v-if="showSkeleton" :rows="query.per_page" :widths="skeletonWidths" />
        <el-table v-show="!showSkeleton" :data="rows" row-key="id" stripe>
          <el-table-column label="名称" min-width="150">
            <template #default="{ row }">
              <span class="key-name">{{ row.name }}</span>
            </template>
          </el-table-column>
          <el-table-column label="密钥前缀" width="148">
            <template #default="{ row }">
              <span class="mono key-prefix">{{ row.key_prefix }}••••••••</span>
            </template>
          </el-table-column>
          <el-table-column label="IP 白名单" min-width="130">
            <template #default="{ row }">
              <span v-if="row.allowed_ips" class="mono cell-dim ip-list">{{ row.allowed_ips }}</span>
              <span v-else class="cell-dim">不限制</span>
            </template>
          </el-table-column>
          <el-table-column label="限流（次/分）" width="120" align="right">
            <template #default="{ row }">
              <span class="mono key-rate">{{ row.rate_limit }}</span>
            </template>
          </el-table-column>
          <el-table-column v-if="!isNarrow" label="最近使用" width="150">
            <template #default="{ row }">
              <span v-if="row.last_used_at" class="mono cell-dim">
                {{ dayjs(row.last_used_at).format('YYYY-MM-DD HH:mm') }}
              </span>
              <span v-else class="cell-dim">从未使用</span>
            </template>
          </el-table-column>
          <el-table-column label="过期时间" width="108">
            <template #default="{ row }">
              <span class="mono" :class="row.expires_at ? '' : 'forever'">
                {{ row.expires_at ? dayjs(row.expires_at).format('YYYY-MM-DD') : '永久' }}
              </span>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="84" align="center">
            <template #default="{ row }">
              <el-tag :type="API_KEY_STATUS[row.status as 0 | 1]?.type ?? 'info'" size="small" round>
                {{ API_KEY_STATUS[row.status as 0 | 1]?.label ?? '未知' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="160" fixed="right" align="center">
            <template #default="{ row }">
              <div class="ops">
                <el-tooltip content="编辑 IP 白名单" placement="top">
                  <el-button
                    size="small"
                    class="whitelist-btn"
                    aria-label="编辑 IP 白名单"
                    :icon="Location"
                    @click="handleEditIPs(row as ApiKey)"
                    >白名单</el-button
                  >
                </el-tooltip>
                <el-dropdown trigger="click" @command="(cmd: string) => handleApiKeyCommand(cmd, row as ApiKey)">
                  <el-button size="small" class="more-btn" aria-label="更多操作">
                    更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                  </el-button>
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item command="rotate" :icon="Refresh" :disabled="row.status === 0"
                        >轮换密钥</el-dropdown-item
                      >
                      <el-dropdown-item command="stats" :icon="DataLine">调用统计</el-dropdown-item>
                      <el-dropdown-item
                        divided
                        command="revoke"
                        :icon="CircleClose"
                        :disabled="row.status === 0"
                        class="menu-danger"
                        >吊销</el-dropdown-item
                      >
                    </el-dropdown-menu>
                  </template>
                </el-dropdown>
              </div>
            </template>
          </el-table-column>
          <template #empty>
            <el-empty description="暂无 API 密钥，点击右上角创建" />
          </template>
        </el-table>
      </div>

      <!-- 窄屏卡片（≤1200px）：保留密钥关键信息与全部操作 -->
      <div v-if="isCompact" class="mobile-cards apikey-mobile" aria-label="API 密钥卡片列表">
        <TableSkeleton v-if="showSkeleton" :rows="4" :widths="['100%']" />
        <template v-else>
          <div v-for="row in rows" :key="row.id" class="mobile-card apikey-card">
            <div class="mobile-card__head">
              <span class="key-name">{{ row.name }}</span>
              <span class="spacer"></span>
              <el-tag :type="API_KEY_STATUS[row.status as 0 | 1]?.type ?? 'info'" size="small" round>
                {{ API_KEY_STATUS[row.status as 0 | 1]?.label ?? '未知' }}
              </el-tag>
            </div>
            <div class="mobile-card__url">
              <span class="mono key-prefix">{{ row.key_prefix }}••••••••</span>
              · 限流 <span class="mono">{{ row.rate_limit }}</span> 次/分
            </div>
            <div class="mobile-card__meta">
              <span class="mono">IP：{{ row.allowed_ips || '不限制' }}</span>
              <span class="mono"
                >最近使用：{{
                  row.last_used_at ? dayjs(row.last_used_at).format('YYYY-MM-DD HH:mm') : '从未使用'
                }}</span
              >
              <span class="mono"
                >有效期：{{ row.expires_at ? dayjs(row.expires_at).format('YYYY-MM-DD') : '永久' }}</span
              >
            </div>
            <div class="mobile-card__ops">
              <el-button size="small" :icon="Location" aria-label="编辑 IP 白名单" @click="handleEditIPs(row as ApiKey)"
                >白名单</el-button
              >
              <el-dropdown trigger="click" @command="(cmd: string) => handleApiKeyCommand(cmd, row as ApiKey)">
                <el-button size="small" class="more-btn" aria-label="更多操作">
                  更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                </el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item command="rotate" :icon="Refresh" :disabled="row.status === 0"
                      >轮换密钥</el-dropdown-item
                    >
                    <el-dropdown-item command="stats" :icon="DataLine">调用统计</el-dropdown-item>
                    <el-dropdown-item
                      divided
                      command="revoke"
                      :icon="CircleClose"
                      :disabled="row.status === 0"
                      class="menu-danger"
                      >吊销</el-dropdown-item
                    >
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
          </div>
          <el-empty v-if="!loading && !rows.length" description="暂无 API 密钥，点击右上角创建" />
        </template>
      </div>

      <div class="app-pager">
        <el-pagination
          v-model:current-page="query.page"
          v-model:page-size="query.per_page"
          :total="total"
          :page-sizes="[10, 20, 50]"
          layout="total, sizes, prev, pager, next"
          background
          @current-change="loadData"
          @size-change="
            () => {
              query.page = 1
              loadData()
            }
          "
        />
      </div>
    </section>

    <!-- 创建弹窗 -->
    <el-dialog
      v-model="createVisible"
      title="创建 API 密钥"
      width="480px"
      :close-on-click-modal="false"
      destroy-on-close
      append-to-body
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-position="top">
        <el-form-item label="密钥用途" prop="name">
          <el-input v-model="form.name" placeholder="如：小程序后端调用" maxlength="64" show-word-limit />
        </el-form-item>
        <el-form-item label="权限范围" prop="permissions">
          <el-select v-model="form.permissions" multiple placeholder="请选择该密钥可调用的接口范围" class="u-w-full">
            <el-option v-for="opt in scopeOptions" :key="opt.value" :label="opt.label" :value="opt.value">
              <span>{{ opt.label }}</span>
              <span class="u-dim u-fs-12 u-ml-8">{{ opt.hint }}</span>
            </el-option>
          </el-select>
        </el-form-item>
        <el-form-item label="IP 白名单（可选）">
          <el-input v-model="form.allowed_ips" placeholder="如 203.0.113.10, 10.0.0.0/24；留空不限制" class="mono" />
        </el-form-item>
        <el-row :gutter="16">
          <el-col :span="12">
            <el-form-item label="限流（次/分钟）" prop="rate_limit">
              <el-input-number v-model="form.rate_limit" :min="1" :max="100000" class="u-w-full" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="有效期">
              <el-select v-model="form.expires_days" placeholder="永久有效" clearable class="u-w-full">
                <el-option label="30 天" :value="30" />
                <el-option label="90 天" :value="90" />
                <el-option label="180 天" :value="180" />
                <el-option label="1 年" :value="365" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>
      </el-form>
      <template #footer>
        <el-button @click="createVisible = false">取消</el-button>
        <el-button type="primary" :loading="creating" @click="handleCreate">创建密钥</el-button>
      </template>
    </el-dialog>

    <!-- 明文结果弹窗（仅一次） -->
    <el-dialog
      v-model="resultVisible"
      title="密钥创建成功"
      width="560px"
      :close-on-click-modal="false"
      :close-on-press-escape="false"
      :show-close="true"
      append-to-body
    >
      <div class="key-result">
        <div class="key-result__warn">
          <el-icon :size="17"><WarningFilled /></el-icon>
          完整密钥仅展示这一次，关闭后无法再次查看，请立即复制保存。
        </div>
        <div class="key-result__name">{{ createdName }}</div>
        <div class="key-result__box">
          <code class="mono">{{ createdKey }}</code>
          <el-button type="primary" :icon="DocumentCopy" @click="copyCreatedKey">复制</el-button>
        </div>
      </div>
      <template #footer>
        <el-button type="primary" @click="copyCreatedKey">复制并关闭前请确认已保存</el-button>
        <el-button @click="resultVisible = false">我已保存，关闭</el-button>
      </template>
    </el-dialog>

    <!-- 统计弹窗 -->
    <el-dialog
      v-model="statsVisible"
      :title="t('调用统计 · {name}', { name: statsKeyName })"
      width="460px"
      :close-on-click-modal="false"
      destroy-on-close
      append-to-body
    >
      <div v-loading="statsLoading" class="key-stats">
        <template v-if="statsData">
          <div class="key-stats__row">
            <div class="key-stats__num">
              <span class="mono">{{ statsData.total_requests.toLocaleString() }}</span>
              <small>累计调用</small>
            </div>
            <div class="key-stats__num">
              <span class="mono">{{ statsData.today_requests.toLocaleString() }}</span>
              <small>今日调用</small>
            </div>
          </div>
          <div v-if="statsData.recent?.length" class="key-stats__bars">
            <div v-for="r in statsData.recent" :key="r.label" class="bar-row">
              <span class="mono bar-label">{{ r.label }}</span>
              <div class="bar-track">
                <div class="bar-fill" :style="{ width: `${(r.count / statsMax()) * 100}%` }"></div>
              </div>
              <span class="mono bar-count">{{ r.count.toLocaleString() }}</span>
            </div>
          </div>
          <el-empty v-else description="暂无调用记录" :image-size="60" />
        </template>
      </div>
    </el-dialog>
  </div>
</template>

<style scoped>
.key-name {
  font-weight: 700;
  color: var(--dwz-ink);
}

.key-prefix {
  font-size: 12.5px;
  color: var(--dwz-petrol-strong);
  background: rgba(21, 94, 239, 0.07);
  padding: 2px 8px;
  border-radius: 6px;
}

.key-rate {
  font-weight: 700;
  color: var(--dwz-ink);
}

.cell-dim {
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.forever {
  color: var(--dwz-good);
  font-weight: 600;
}

/* 明文结果 */
.key-result__warn {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 11px 14px;
  border-radius: 9px;
  background: rgba(220, 38, 38, 0.07);
  border: 1px solid rgba(220, 38, 38, 0.25);
  color: #b91c1c;
  font-size: 13px;
  line-height: 1.55;
  margin-bottom: 16px;
}

.key-result__name {
  font-weight: 800;
  color: var(--dwz-ink);
  margin-bottom: 8px;
}

.key-result__box {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 13px 15px;
  border-radius: 10px;
  background: var(--dwz-ink-bg);
}

.key-result__box code {
  flex: 1;
  color: #ffd58a;
  font-size: 13px;
  word-break: break-all;
  line-height: 1.6;
  user-select: all;
}

/* 统计弹窗 */
.key-stats__row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
  margin-bottom: 18px;
}

.key-stats__num {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 3px;
  padding: 14px 0;
  border-radius: 10px;
  background: #f4f8f8;
  border: 1px solid var(--dwz-line);
}

.key-stats__num span {
  font-size: 24px;
  font-weight: 700;
  color: var(--dwz-ink);
}

.key-stats__num small {
  font-size: 11.5px;
  color: var(--dwz-text-dim);
}

.bar-row {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 8px;
}

.bar-label {
  width: 76px;
  font-size: 11px;
  color: var(--dwz-text-dim);
  flex-shrink: 0;
}

.bar-track {
  flex: 1;
  height: 10px;
  border-radius: 5px;
  background: #eef3f4;
  overflow: hidden;
}

.bar-fill {
  height: 100%;
  border-radius: 5px;
  background: linear-gradient(90deg, var(--dwz-petrol), var(--dwz-ink-block));
  transition: width 0.5s cubic-bezier(0.22, 1, 0.36, 1);
  min-width: 2px;
}

.bar-count {
  width: 62px;
  text-align: right;
  font-size: 11.5px;
  font-weight: 700;
  color: var(--dwz-ink);
  flex-shrink: 0;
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

.mini-btn:hover:not(:disabled) {
  color: var(--dwz-petrol);
  border-color: var(--dwz-petrol);
  transform: translateY(-1px);
  box-shadow: 0 3px 8px rgba(21, 94, 239, 0.15);
}

.mini-btn--danger:hover:not(:disabled) {
  color: var(--dwz-bad);
  border-color: var(--dwz-bad);
  box-shadow: 0 3px 8px rgba(220, 38, 38, 0.14);
}

.mini-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.ops {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  justify-content: center;
}

.whitelist-btn,
.more-btn {
  margin-left: 0;
}

.el-dropdown-menu__item.menu-danger:not(.is-disabled),
.el-dropdown-menu__item.menu-danger:not(.is-disabled):hover {
  color: var(--dwz-bad);
}

:deep(.el-form-item__label) {
  font-weight: 700;
  color: var(--dwz-ink);
}

.ip-list {
  display: inline-block;
  max-width: 220px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  vertical-align: bottom;
}
</style>
