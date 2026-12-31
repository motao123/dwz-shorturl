<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import dayjs from 'dayjs'
import { ElMessage } from 'element-plus/es/components/message/index'
import { confirmDanger } from '@/utils/confirm'
import type { FormRules, FormInstance, TableInstance } from 'element-plus'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import { Search, Plus, EditPen, Delete, Refresh, CircleCheck, CircleClose } from '@element-plus/icons-vue'
import { t } from '@/i18n'
import {
  listDomains,
  createDomain,
  updateDomain,
  deleteDomain,
  checkDomain,
  batchUpdateStatus,
  type Domain,
  type DomainPayload
} from '@/api/domains'
import TableSkeleton from '@/components/TableSkeleton.vue'
import { useResponsive } from '@/composables/useResponsive'

const { isMobile } = useResponsive()

const loading = ref(false)
/** 首次加载是否完成：首屏骨架 → 内容，此后不再整表遮罩（见 DESIGN.md 加载态规范） */
const initialized = ref(false)
const showSkeleton = computed(() => loading.value && !initialized.value)
const skeletonWidths = ['44px', 'minmax(180px, 1fr)', '70px', '90px', '70px', 'minmax(150px, 1fr)', '160px']
const rows = ref<Domain[]>([])
const selected = ref<Domain[]>([])
const tableRef = ref<TableInstance>()

// 全局搜索跳转带 ?keyword=…：初始化与同页跳转时同步到搜索框并重新加载
const route = useRoute()
const initialKeyword = typeof route.query.keyword === 'string' ? route.query.keyword : ''
const searchKeyword = ref(initialKeyword)
const statusFilter = ref<number | ''>('')
watch(
  () => route.query.keyword,
  (k) => {
    const next = typeof k === 'string' ? k : ''
    if (next === searchKeyword.value) return
    searchKeyword.value = next
    void loadData()
  }
)

/* ---------------- 弹窗 ---------------- */

const dialogVisible = ref(false)
const submitting = ref(false)
const editingRow = ref<Domain | null>(null)
const isEdit = computed(() => Boolean(editingRow.value))

const formRef = ref<FormInstance>()

interface FormState {
  domain: string
  scheme: string
  name: string
  project: string
  priority: number
  status: 0 | 1
  fallback_invalid_url: string
  fallback_expired_url: string
  fallback_exhausted_url: string
}

const form = reactive<FormState>({
  domain: '',
  scheme: 'https',
  name: '',
  project: '',
  priority: 50,
  status: 1,
  fallback_invalid_url: '',
  fallback_expired_url: '',
  fallback_exhausted_url: ''
})

/** 兜底地址校验（v1.41）：允许留空；非空时必须是 http/https 完整网址且不含账号密码 */
function validateFallbackURL(_rule: unknown, value: string, callback: (err?: Error) => void) {
  const v = String(value ?? '').trim()
  if (!v) return callback()
  if (v.length > 2048) return callback(new Error('网址不能超过 2048 个字符'))
  try {
    const u = new URL(v)
    if (
      (u.protocol !== 'http:' && u.protocol !== 'https:') ||
      !u.hostname ||
      u.username ||
      u.password ||
      /[\r\n\t]/.test(v)
    ) {
      return callback(new Error('请输入 http:// 或 https:// 开头的完整网址'))
    }
  } catch {
    return callback(new Error('请输入 http:// 或 https:// 开头的完整网址'))
  }
  callback()
}

const rules: FormRules = {
  domain: [{ required: true, message: '请输入域名', trigger: 'blur' }],
  scheme: [{ required: true, message: '请选择协议', trigger: 'change' }],
  fallback_invalid_url: [{ validator: validateFallbackURL, trigger: 'blur' }],
  fallback_expired_url: [{ validator: validateFallbackURL, trigger: 'blur' }],
  fallback_exhausted_url: [{ validator: validateFallbackURL, trigger: 'blur' }]
}

/* ---------------- 状态映射 ---------------- */

const STATUS_MAP: Record<number, { label: string; type: 'success' | 'info' | 'danger' }> = {
  1: { label: '启用', type: 'success' },
  0: { label: '停用', type: 'info' },
  2: { label: '异常', type: 'danger' }
}

const CHECK_MAP: Record<string, { label: string; type: 'success' | 'info' | 'danger' }> = {
  ok: { label: '正常', type: 'success' },
  fail: { label: '失败', type: 'danger' },
  pending: { label: '待检测', type: 'info' }
}

/* ---------------- 数据加载 ---------------- */

async function loadData() {
  loading.value = true
  try {
    const res = await listDomains(statusFilter.value !== '' ? (statusFilter.value as number) : undefined)
    rows.value = Array.isArray(res) ? res : []
    initialized.value = true
  } catch (err) {
    rows.value = []
    ElMessage.error(err instanceof Error ? err.message : '加载域名列表失败')
  } finally {
    loading.value = false
  }
}

const filteredRows = computed<Domain[]>(() => {
  const kw = searchKeyword.value.trim().toLowerCase()
  if (!kw) return rows.value
  return rows.value.filter((r) => r.domain.toLowerCase().includes(kw) || (r.name ?? '').toLowerCase().includes(kw))
})

/* ---------------- 增删改 ---------------- */

function resetForm() {
  form.domain = ''
  form.scheme = 'https'
  form.name = ''
  form.project = ''
  form.priority = 50
  form.status = 1
  form.fallback_invalid_url = ''
  form.fallback_expired_url = ''
  form.fallback_exhausted_url = ''
  formRef.value?.clearValidate()
}

function openCreate() {
  editingRow.value = null
  resetForm()
  dialogVisible.value = true
}

function openEdit(row: Domain) {
  editingRow.value = row
  form.domain = row.domain
  form.scheme = row.scheme
  form.name = row.name ?? ''
  form.project = row.project ?? ''
  form.priority = row.priority ?? 50
  form.status = row.status === 1 ? 1 : 0
  form.fallback_invalid_url = row.fallback_invalid_url ?? ''
  form.fallback_expired_url = row.fallback_expired_url ?? ''
  form.fallback_exhausted_url = row.fallback_exhausted_url ?? ''
  dialogVisible.value = true
}

async function handleSubmit() {
  if (!formRef.value) return
  try {
    await formRef.value.validate()
  } catch {
    return
  }

  submitting.value = true
  try {
    const payload: DomainPayload = {
      domain: form.domain.trim(),
      scheme: form.scheme,
      name: form.name.trim() || undefined,
      project: form.project.trim() || undefined,
      priority: form.priority,
      status: form.status,
      fallback_invalid_url: form.fallback_invalid_url.trim(),
      fallback_expired_url: form.fallback_expired_url.trim(),
      fallback_exhausted_url: form.fallback_exhausted_url.trim()
    }
    if (isEdit.value && editingRow.value) {
      await updateDomain(editingRow.value.id, payload)
      ElMessage.success('域名已更新')
    } else {
      await createDomain(payload)
      ElMessage.success('域名创建成功')
    }
    dialogVisible.value = false
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '保存失败')
  } finally {
    submitting.value = false
  }
}

async function handleRemove(row: Domain) {
  try {
    await confirmDanger(`确定删除域名「${row.domain}」吗？该操作不可撤销，使用该域名的短链将受影响。`, '删除域名确认', {
      confirmButtonText: '删除域名'
    })
  } catch {
    return
  }
  try {
    await deleteDomain(row.id)
    ElMessage.success('域名已删除')
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '删除失败')
  }
}

/* ---------------- 检测 ---------------- */

async function handleCheck(row: Domain) {
  try {
    await checkDomain(row.id)
    ElMessage.success(`已触发域名「${row.domain}」的检测，结果已刷新`)
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '检测失败')
  }
}

/* ---------------- 批量状态 ---------------- */

async function handleBatchStatus(status: number) {
  if (!selected.value.length) return
  const label = status === 1 ? '启用' : '停用'
  try {
    await ElMessageBox.confirm(`确定批量${label}选中的 ${selected.value.length} 个域名吗？`, `批量${label}`, {
      confirmButtonText: `批量${label}`,
      cancelButtonText: '取消',
      type: 'warning'
    })
  } catch {
    return
  }
  try {
    await batchUpdateStatus(
      selected.value.map((r) => r.id),
      status
    )
    ElMessage.success(`已批量${label} ${selected.value.length} 个域名`)
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : `批量${label}失败`)
  }
}

/* ---------------- 移动端卡片勾选 ---------------- */

/** 卡片视图没有表格 selection 列，这里维护同一份 selected，批量按钮行为不变 */
function toggleCardSelect(row: Domain, checked: boolean) {
  const next = new Map<number, Domain>()
  for (const r of selected.value) next.set(r.id, r)
  if (checked) next.set(row.id, row)
  else next.delete(row.id)
  selected.value = [...next.values()]
}

function isSelected(row: Domain): boolean {
  return selected.value.some((r) => r.id === row.id)
}

/** 取消选择：同时清空桌面表格勾选与移动端卡片勾选（两者共用 selected） */
function clearSelection() {
  tableRef.value?.clearSelection()
  selected.value = []
}

onMounted(loadData)

/** 证书剩余天数：负数表示已过期 */
function sslDaysLeft(expireAt: string): number {
  return Math.ceil((new Date(expireAt).getTime() - Date.now()) / 86400000)
}

/** v1.41 已配置的兜底跳转摘要（如「无效码 / 过期」），未配置返回空串 */
function fallbackSummary(row: Domain): string {
  const parts: string[] = []
  if (row.fallback_invalid_url) parts.push('无效码')
  if (row.fallback_expired_url) parts.push('过期')
  if (row.fallback_exhausted_url) parts.push('次数耗尽')
  return parts.join(' / ')
}
</script>

<template>
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">域名管理</h1>
        <p class="app-page__desc">{{ t('共 {n} 个域名', { n: rows.length }) }}</p>
      </div>
      <div class="head-actions">
        <el-button type="primary" :icon="Plus" @click="openCreate">添加域名</el-button>
      </div>
    </div>

    <!-- 选择条：仅在有勾选时出现，未选中不渲染/不占位 -->
    <div v-if="selected.length" class="batch-bar" role="region" aria-label="批量操作" data-testid="batch-bar">
      <span class="batch-bar__count">{{ t('已选 {n} 项', { n: selected.length }) }}</span>
      <el-button size="small" type="primary" plain :icon="CircleCheck" @click="handleBatchStatus(1)"
        >批量启用</el-button
      >
      <el-button size="small" type="primary" plain :icon="CircleClose" @click="handleBatchStatus(0)"
        >批量停用</el-button
      >
      <el-button size="small" text aria-label="取消选择" @click="clearSelection">取消选择</el-button>
    </div>

    <section class="app-card">
      <!-- 筛选条 -->
      <div class="app-toolbar">
        <el-input
          v-model="searchKeyword"
          placeholder="搜索域名 / 备注"
          :prefix-icon="Search"
          clearable
          class="toolbar-search"
        />
        <el-select
          v-model="statusFilter"
          placeholder="状态"
          aria-label="按状态筛选"
          clearable
          class="toolbar-select"
          @change="loadData"
        >
          <el-option label="启用" :value="1" />
          <el-option label="停用" :value="0" />
          <el-option label="异常" :value="2" />
        </el-select>
      </div>

      <!-- 表格（桌面端） -->
      <div v-if="!isMobile" class="app-table-wrap">
        <!-- 首屏骨架：尺寸与真实列对齐，避免 CLS -->
        <TableSkeleton v-if="showSkeleton" :rows="8" :widths="skeletonWidths" />
        <el-table
          ref="tableRef"
          v-show="!showSkeleton"
          :data="filteredRows"
          row-key="id"
          stripe
          @selection-change="(val: Domain[]) => (selected = val)"
        >
          <el-table-column type="selection" width="44" />
          <el-table-column label="域名" min-width="200">
            <template #default="{ row }">
              <span class="domain mono">{{ row.domain }}</span>
              <div v-if="row.name" class="row-sub">{{ row.name }}</div>
              <div v-if="fallbackSummary(row as Domain)" class="row-sub fallback-badge">
                兜底：{{ fallbackSummary(row as Domain) }}
              </div>
            </template>
          </el-table-column>
          <el-table-column label="协议" width="80" align="center">
            <template #default="{ row }">
              <el-tag size="small" effect="plain" round>{{ row.scheme }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="项目" min-width="100">
            <template #default="{ row }">
              <span class="row-sub">{{ row.project || '-' }}</span>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="80" align="center">
            <template #default="{ row }">
              <el-tag :type="STATUS_MAP[row.status as 0 | 1 | 2]?.type ?? 'info'" size="small" effect="light" round>
                {{ STATUS_MAP[row.status as 0 | 1 | 2]?.label ?? '未知' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="优先级" width="70" align="center">
            <template #default="{ row }">
              <span class="mono priority">{{ row.priority }}</span>
            </template>
          </el-table-column>
          <el-table-column label="健康" width="120" align="center">
            <template #default="{ row }">
              <div class="health-cell">
                <el-tag :type="CHECK_MAP[row.dns_status]?.type ?? 'info'" size="small" effect="plain" round>
                  DNS {{ CHECK_MAP[row.dns_status]?.label ?? '-' }}
                </el-tag>
                <el-tag :type="CHECK_MAP[row.ssl_status]?.type ?? 'info'" size="small" effect="plain" round>
                  SSL {{ CHECK_MAP[row.ssl_status]?.label ?? '-' }}
                </el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="证书到期" width="130" align="center">
            <template #default="{ row }">
              <template v-if="row.ssl_expire_at">
                <span class="mono ssl-date">{{ dayjs(row.ssl_expire_at).format('YYYY-MM-DD') }}</span>
                <span
                  v-if="sslDaysLeft(row.ssl_expire_at) <= 30"
                  class="ssl-warn"
                  :class="{ 'ssl-warn--expired': sslDaysLeft(row.ssl_expire_at) < 0 }"
                >
                  {{
                    sslDaysLeft(row.ssl_expire_at) < 0
                      ? t('已过期')
                      : t('{n} 天后到期', { n: sslDaysLeft(row.ssl_expire_at) })
                  }}
                </span>
              </template>
              <span v-else class="mono ssl-none">—</span>
            </template>
          </el-table-column>
          <el-table-column label="链接数" width="80" align="right">
            <template #default="{ row }">
              <span class="mono clicks">{{ row.link_count ?? 0 }}</span>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="122" fixed="right" align="center">
            <template #default="{ row }">
              <div class="ops">
                <el-tooltip content="编辑" placement="top">
                  <button class="mini-btn" aria-label="编辑域名" @click="openEdit(row as Domain)">
                    <el-icon :size="13"><EditPen /></el-icon>
                  </button>
                </el-tooltip>
                <el-tooltip content="检测" placement="top">
                  <button class="mini-btn" aria-label="检测域名" @click="handleCheck(row as Domain)">
                    <el-icon :size="13"><Refresh /></el-icon>
                  </button>
                </el-tooltip>
                <el-tooltip content="删除" placement="top">
                  <button class="mini-btn mini-btn--danger" aria-label="删除域名" @click="handleRemove(row as Domain)">
                    <el-icon :size="13"><Delete /></el-icon>
                  </button>
                </el-tooltip>
              </div>
            </template>
          </el-table-column>
          <template #empty>
            <el-empty description="暂无域名数据，点击右上角「添加域名」配置第一个域名" />
          </template>
        </el-table>
      </div>

      <!-- 移动端卡片（≤640px）：域名、健康状态、证书到期与全部行操作 -->
      <div v-if="isMobile" class="mobile-cards domain-mobile" aria-label="域名卡片列表">
        <TableSkeleton v-if="showSkeleton" :rows="4" :widths="['100%']" />
        <template v-else>
          <div v-for="row in filteredRows" :key="row.id" class="mobile-card domain-card">
            <div class="mobile-card__head">
              <el-checkbox
                :model-value="isSelected(row as Domain)"
                aria-label="选择域名"
                @change="(v: string | number | boolean) => toggleCardSelect(row as Domain, Boolean(v))"
              />
              <span class="domain mono">{{ row.domain }}</span>
              <span class="spacer"></span>
              <el-tag :type="STATUS_MAP[row.status as 0 | 1 | 2]?.type ?? 'info'" size="small" effect="light" round>
                {{ STATUS_MAP[row.status as 0 | 1 | 2]?.label ?? '未知' }}
              </el-tag>
            </div>
            <div v-if="row.name" class="mobile-card__title">{{ row.name }}</div>
            <div class="mobile-card__meta">
              <span class="mono">协议 {{ row.scheme }}</span>
              <span>项目 {{ row.project || '-' }}</span>
              <span class="mono">优先级 {{ row.priority }}</span>
              <span class="mono">链接数 {{ row.link_count ?? 0 }}</span>
              <span v-if="fallbackSummary(row as Domain)">兜底 {{ fallbackSummary(row as Domain) }}</span>
            </div>
            <div class="mobile-card__meta">
              <el-tag :type="CHECK_MAP[row.dns_status]?.type ?? 'info'" size="small" effect="plain" round>
                DNS {{ CHECK_MAP[row.dns_status]?.label ?? '-' }}
              </el-tag>
              <el-tag :type="CHECK_MAP[row.ssl_status]?.type ?? 'info'" size="small" effect="plain" round>
                SSL {{ CHECK_MAP[row.ssl_status]?.label ?? '-' }}
              </el-tag>
              <template v-if="row.ssl_expire_at">
                <span class="mono ssl-date">{{ dayjs(row.ssl_expire_at).format('YYYY-MM-DD') }}</span>
                <span
                  v-if="sslDaysLeft(row.ssl_expire_at) <= 30"
                  class="ssl-warn"
                  :class="{ 'ssl-warn--expired': sslDaysLeft(row.ssl_expire_at) < 0 }"
                >
                  {{
                    sslDaysLeft(row.ssl_expire_at) < 0
                      ? t('已过期')
                      : t('{n} 天后到期', { n: sslDaysLeft(row.ssl_expire_at) })
                  }}
                </span>
              </template>
            </div>
            <div class="mobile-card__ops">
              <el-button size="small" @click="openEdit(row as Domain)">编辑</el-button>
              <el-button size="small" @click="handleCheck(row as Domain)">检测</el-button>
              <el-button size="small" type="danger" plain @click="handleRemove(row as Domain)">删除</el-button>
            </div>
          </div>
          <el-empty
            v-if="!loading && !filteredRows.length"
            description="暂无域名数据，点击右上角「添加域名」配置第一个域名"
          />
        </template>
      </div>
    </section>

    <!-- 新建 / 编辑弹窗 -->
    <el-dialog
      v-model="dialogVisible"
      :title="isEdit ? '编辑域名' : '添加域名'"
      width="540px"
      :close-on-click-modal="false"
      destroy-on-close
      append-to-body
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-position="top" @submit.prevent>
        <el-form-item label="域名" prop="domain" required>
          <el-input v-model="form.domain" placeholder="如 dwz.cn" clearable class="mono" />
        </el-form-item>

        <el-row :gutter="16">
          <el-col :span="12">
            <el-form-item label="协议" prop="scheme" required>
              <el-select v-model="form.scheme" class="u-w-full">
                <el-option label="https" value="https" />
                <el-option label="http" value="http" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="优先级">
              <el-input-number
                v-model="form.priority"
                :min="0"
                :max="9999"
                controls-position="right"
                class="u-w-full"
              />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="16">
          <el-col :span="12">
            <el-form-item label="备注">
              <el-input v-model="form.name" placeholder="便于识别的备注名" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="项目">
              <el-input v-model="form.project" placeholder="所属项目" clearable />
            </el-form-item>
          </el-col>
        </el-row>

        <el-form-item label="状态">
          <el-radio-group v-model="form.status">
            <el-radio :value="1">启用</el-radio>
            <el-radio :value="0">停用</el-radio>
          </el-radio-group>
        </el-form-item>

        <div class="fallback-section">
          <div class="fallback-head">
            <span class="fallback-title">失效兜底跳转</span>
            <span class="fallback-tip">可选：异常时 302 跳转到指定页面，留空保持默认错误页，不计点击</span>
          </div>
          <el-form-item label="无效短码兜底地址" prop="fallback_invalid_url">
            <el-input
              v-model="form.fallback_invalid_url"
              placeholder="短码不存在或格式错误时跳转，如 https://example.com/404"
              clearable
              class="mono"
            />
          </el-form-item>
          <el-form-item label="已过期短链兜底地址" prop="fallback_expired_url">
            <el-input
              v-model="form.fallback_expired_url"
              placeholder="短链过期后跳转，如 https://example.com/expired"
              clearable
              class="mono"
            />
          </el-form-item>
          <el-form-item label="访问次数耗尽兜底地址" prop="fallback_exhausted_url">
            <el-input
              v-model="form.fallback_exhausted_url"
              placeholder="短链达到访问上限后跳转，如 https://example.com/limit"
              clearable
              class="mono"
            />
          </el-form-item>
        </div>
      </el-form>

      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="handleSubmit">
          {{ isEdit ? '保存修改' : '添加域名' }}
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.head-actions {
  display: flex;
  gap: 10px;
}

/* 选中后的批量选择条（与短链管理/会员中心一致的口径） */
.batch-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
  padding: 9px 12px;
  border: 1px solid color-mix(in srgb, var(--dwz-petrol) 25%, var(--dwz-line));
  border-radius: 10px;
  background: var(--dwz-brand-soft);
}

.batch-bar__count {
  margin-right: 4px;
  font-size: 12.5px;
  font-weight: 650;
  color: var(--dwz-petrol);
}

.batch-bar .el-button {
  margin-left: 0;
}

.domain {
  font-size: 13.5px;
  font-weight: 700;
  color: var(--dwz-petrol);
}

.row-sub {
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.priority {
  font-weight: 700;
  color: var(--dwz-ink);
  font-variant-numeric: tabular-nums;
}

.clicks {
  font-weight: 700;
  color: var(--dwz-ink);
  font-variant-numeric: tabular-nums;
}

.health-cell {
  display: flex;
  flex-direction: column;
  gap: 3px;
  align-items: center;
}

/* 行内迷你操作按钮 */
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

.mini-btn:hover {
  color: var(--dwz-petrol);
  border-color: var(--dwz-petrol);
  transform: translateY(-1px);
  box-shadow: 0 3px 8px rgba(21, 94, 239, 0.15);
}

.mini-btn--danger:hover {
  color: var(--dwz-bad);
  border-color: var(--dwz-bad);
  box-shadow: 0 3px 8px rgba(220, 38, 38, 0.14);
}

.ops {
  display: inline-flex;
  gap: 6px;
  justify-content: center;
}

:deep(.el-form-item__label) {
  font-weight: 700;
  color: var(--dwz-ink);
}

.ssl-date {
  display: block;
  font-size: 11.5px;
  color: var(--dwz-text);
}
.ssl-warn {
  display: inline-block;
  margin-top: 2px;
  font-size: 10.5px;
  font-weight: 650;
  color: var(--dwz-warn);
}
.ssl-warn--expired {
  color: var(--dwz-bad);
}
.ssl-none {
  color: var(--dwz-text-dim);
}

.fallback-badge {
  color: var(--dwz-petrol);
}

.fallback-section {
  margin-top: 4px;
  padding-top: 14px;
  border-top: 1px dashed var(--dwz-line);
}

.fallback-head {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 10px;
  align-items: baseline;
  margin-bottom: 10px;
}

.fallback-title {
  font-size: 13px;
  font-weight: 700;
  color: var(--dwz-ink);
}

.fallback-tip {
  font-size: 12px;
  line-height: 1.5;
  color: var(--dwz-text-dim);
}
</style>
