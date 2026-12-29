<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useResponsive } from '@/composables/useResponsive'
import { ElMessage } from 'element-plus/es/components/message/index'
import { confirmDanger } from '@/utils/confirm'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import { Search, Delete, CircleCheck, ChatLineSquare, ArrowDown } from '@element-plus/icons-vue'
import type { TableInstance } from 'element-plus'
import dayjs from 'dayjs'
import { t } from '@/i18n'
import {
  FEEDBACK_OPTIONS,
  feedbackLabel,
  feedbackTagType,
  feedbackResultMessage,
  isNotifiableEmail,
  notifyLabel,
  notifyTagType,
  shouldNotify
} from '@/utils/violationFeedback'
import {
  listViolations,
  markViolationReviewed,
  removeViolation,
  batchMarkViolationsReviewed,
  batchRemoveViolations,
  setViolationFeedback,
  getViolationNotificationStatus,
  type ViolationReview,
  type Reviewed,
  type FeedbackResult
} from '@/api/violations'
import TableSkeleton from '@/components/TableSkeleton.vue'

const { isCompact, isNarrow } = useResponsive()

/** 首屏加载：仅此时展示骨架屏 */
const loading = ref(false)
/** 静默刷新：翻页/筛选时不遮罩，仅顶部细进度条 */
const refreshing = ref(false)
/** 首次加载是否完成，作为骨架屏与内容的切换开关 */
const initialized = ref(false)
const rows = ref<ViolationReview[]>([])
const total = ref(0)
const selectedRows = ref<ViolationReview[]>([])
const tableRef = ref<TableInstance>()
const selectedIds = computed(() => selectedRows.value.map((r) => r.id))

/** 骨架行数取 page-size，尺寸与真实表格一致，避免 CLS */
const skeletonRows = computed(() => Math.min(query.per_page || 20, 20))
/** 骨架列宽与真实列（目标地址 / 命中原因 / 来源 / IP / 状态 / 备注 / 时间 / 操作）对齐 */
const skeletonWidths = computed(() =>
  isNarrow.value
    ? ['44px', 'minmax(140px, 1fr)', '90px', '120px', '80px', 'minmax(96px, 1fr)', '136px', '130px']
    : [
        '44px',
        'minmax(140px, 1fr)',
        '90px',
        '76px',
        'minmax(90px, 1fr)',
        '120px',
        '80px',
        'minmax(96px, 1fr)',
        '70px',
        '136px',
        '130px'
      ]
)

const showSkeleton = computed(() => loading.value && !initialized.value)
const isBusy = computed(() => loading.value || refreshing.value)

const query = reactive({ page: 1, per_page: 20, keyword: '', reviewed: '' as Reviewed | '' })

// 全局搜索跳转带 ?keyword=…（工单号/短码/URL）：首次进入与同页跳转都还原关键词
const route = useRoute()
function routeKeyword(): string {
  const k = route.query.keyword
  return typeof k === 'string' ? k : ''
}
if (routeKeyword()) query.keyword = routeKeyword()
watch(
  () => route.query.keyword,
  (k) => {
    const next = typeof k === 'string' ? k : ''
    if (next === query.keyword) return
    query.keyword = next
    query.page = 1
    void loadData()
  }
)

/* ---------------- 举报处理结果反馈（P2-2） ---------------- */

/** SMTP 是否可用：不可用时在弹窗里明确说明「勾了也不会发」 */
const notifyEnabled = ref(false)
void getViolationNotificationStatus()
  .then((r) => {
    notifyEnabled.value = Boolean(r?.enabled)
  })
  .catch(() => {
    notifyEnabled.value = false
  })

const feedbackVisible = ref(false)
const feedbackTarget = ref<ViolationReview | null>(null)
const feedbackSaving = ref(false)
const feedbackForm = reactive({
  result: 'removed' as FeedbackResult,
  note: '',
  notify: false
})

function openFeedback(row: ViolationReview) {
  feedbackTarget.value = row
  feedbackForm.result = (row.feedback_result as FeedbackResult) || 'removed'
  feedbackForm.note = row.feedback_note ?? ''
  // 已通知过就不再默认勾选，避免重复通知同一个举报人
  feedbackForm.notify = false
  feedbackVisible.value = true
}

/** 举报人未留可用邮箱时，通知 checkbox 没有意义 */
const canNotifyTarget = computed(() => notifyEnabled.value && isNotifiableEmail(feedbackTarget.value?.contact))

async function submitFeedback() {
  const row = feedbackTarget.value
  if (!row) return
  if (!feedbackForm.result) {
    ElMessage.warning('请选择处理结果')
    return
  }
  feedbackSaving.value = true
  try {
    const notify = shouldNotify(feedbackForm.notify, notifyEnabled.value, row.contact)
    const res = await setViolationFeedback(row.id, {
      result: feedbackForm.result,
      note: feedbackForm.note,
      notify
    })
    const msg = feedbackResultMessage(res, notify)
    if (res.notify_status === 'skipped' && notify) ElMessage.warning(msg)
    else ElMessage.success(msg)
    feedbackVisible.value = false
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '保存处理结果失败')
  } finally {
    feedbackSaving.value = false
  }
}

/**
 * 加载违规记录。
 * @param silent 静默模式：已有数据时不再遮罩整表
 */
async function loadData(silent = initialized.value) {
  if (silent) {
    refreshing.value = true
  } else {
    loading.value = true
  }
  try {
    const res = await listViolations({ ...query })
    if (Array.isArray(res)) {
      rows.value = res
      total.value = res.length
    } else {
      rows.value = res?.list ?? []
      total.value = res?.total ?? 0
    }
    selectedRows.value = []
    initialized.value = true
  } catch (err) {
    if (!silent) {
      rows.value = []
      total.value = 0
    }
    ElMessage.error(err instanceof Error ? err.message : '加载违规记录失败')
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

async function handleReview(row: ViolationReview) {
  let note: string
  try {
    const { value } = await ElMessageBox.prompt('归档该记录，可填写处理备注', '标记已审', {
      confirmButtonText: '确认归档',
      cancelButtonText: '取消',
      inputPlaceholder: '备注（可选）',
      inputValue: row.note ?? ''
    })
    note = value
  } catch {
    return
  }
  try {
    await markViolationReviewed(row.id, note)
    ElMessage.success('已归档')
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '操作失败')
  }
}

async function handleRemove(row: ViolationReview) {
  try {
    await confirmDanger('确定删除该条违规记录吗？该操作不可撤销。', '删除违规记录确认', {
      confirmButtonText: '删除记录'
    })
  } catch {
    return
  }
  try {
    await removeViolation(row.id)
    ElMessage.success('已删除')
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '删除失败')
  }
}

function handleSelectionChange(selection: ViolationReview[]) {
  selectedRows.value = selection
}

/** 移动端卡片勾选与桌面表格共用 selectedRows */
function toggleCardSelect(row: ViolationReview, checked: boolean) {
  const map = new Map<number, ViolationReview>()
  for (const item of selectedRows.value) map.set(item.id, item)
  if (checked) map.set(row.id, row)
  else map.delete(row.id)
  selectedRows.value = [...map.values()]
}

/** 取消选择：同时清空桌面表格勾选与移动端卡片勾选（两者共用 selectedRows） */
function clearSelection() {
  tableRef.value?.clearSelection()
  selectedRows.value = []
}

async function handleBatchReview() {
  if (!selectedIds.value.length) return
  let note: string
  try {
    const { value } = await ElMessageBox.prompt(
      `将选中的 ${selectedIds.value.length} 条记录批量归档，可填写统一备注`,
      '批量归档',
      {
        confirmButtonText: '确认归档',
        cancelButtonText: '取消',
        inputPlaceholder: '备注（可选）'
      }
    )
    note = value
  } catch {
    return
  }
  try {
    const res = await batchMarkViolationsReviewed(selectedIds.value, note)
    ElMessage.success(`已归档 ${res.affected} 条`)
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '批量归档失败')
  }
}

async function handleBatchRemove() {
  if (!selectedIds.value.length) return
  try {
    await confirmDanger(
      `确定删除选中的 ${selectedIds.value.length} 条违规记录吗？该操作不可撤销。`,
      '批量删除违规记录确认',
      { confirmButtonText: '批量删除' }
    )
  } catch {
    return
  }
  try {
    const res = await batchRemoveViolations(selectedIds.value)
    ElMessage.success(`已删除 ${res.affected} 条`)
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '批量删除失败')
  }
}

/** 行内「更多」菜单：桌面与移动端共用，复用原审核/删除逻辑。 */
function handleViolationCommand(command: string, row: ViolationReview) {
  if (command === 'review') void handleReview(row)
  else if (command === 'remove') void handleRemove(row)
}

onMounted(() => loadData(false))
</script>

<template>
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">违规审核</h1>
        <p class="app-page__desc">{{ t('共 {n} 条记录', { n: total }) }}</p>
      </div>
    </div>

    <!-- 选择条：仅在有勾选时出现，未选中不渲染/不占位 -->
    <div v-if="selectedIds.length" class="batch-bar" role="region" aria-label="批量操作" data-testid="batch-bar">
      <span class="batch-bar__count">{{ t('已选 {n} 项', { n: selectedIds.length }) }}</span>
      <el-button size="small" type="primary" plain :icon="CircleCheck" @click="handleBatchReview">批量归档</el-button>
      <el-button size="small" type="danger" plain :icon="Delete" @click="handleBatchRemove">批量删除</el-button>
      <el-button size="small" text aria-label="取消选择" @click="clearSelection">取消选择</el-button>
    </div>

    <section class="app-card">
      <div class="app-toolbar">
        <el-input
          v-model="query.keyword"
          placeholder="搜索链接 / 原因"
          :prefix-icon="Search"
          clearable
          class="u-w-260"
          @keyup.enter="
            () => {
              query.page = 1
              loadData()
            }
          "
          @clear="
            () => {
              query.page = 1
              loadData()
            }
          "
        />
        <el-select
          v-model="query.reviewed"
          placeholder="状态"
          aria-label="按审核状态筛选"
          clearable
          class="u-w-130"
          @change="
            () => {
              query.page = 1
              loadData()
            }
          "
        >
          <el-option label="待审核" :value="0" />
          <el-option label="已归档" :value="1" />
        </el-select>
        <el-button
          type="primary"
          :icon="Search"
          @click="
            () => {
              query.page = 1
              loadData()
            }
          "
          >查询</el-button
        >
      </div>

      <div v-if="!isCompact" class="app-table-wrap dwz-silent" :class="{ 'is-loading': showSkeleton }">
        <!-- 首屏骨架：行数取 page-size，尺寸与真实表格一致，避免 CLS -->
        <TableSkeleton v-if="showSkeleton" :rows="skeletonRows" :widths="skeletonWidths" />
        <!-- 静默刷新指示：翻页/筛选不再整表遮罩 -->
        <span v-if="refreshing" class="dwz-silent__bar" aria-hidden="true" />
        <el-table
          ref="tableRef"
          v-show="!showSkeleton"
          :data="rows"
          row-key="id"
          stripe
          @selection-change="handleSelectionChange"
        >
          <el-table-column type="selection" width="44" />
          <el-table-column label="目标地址 / 被举报短码" min-width="140">
            <template #default="{ row }">
              <span class="v-url">{{ row.url }}</span>
              <div v-if="row.uid" class="row-sub mono">短码 {{ row.uid }}</div>
            </template>
          </el-table-column>
          <el-table-column prop="reason" label="原因 / 类型" min-width="90">
            <template #default="{ row }">
              <el-tag size="small" effect="plain" round>{{ row.reason || '—' }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column v-if="!isNarrow" label="来源" width="76" align="center">
            <template #default="{ row }">
              <el-tag
                size="small"
                effect="plain"
                round
                :type="row.source === 'batch' ? 'success' : row.source === 'report' ? 'warning' : 'info'"
              >
                {{ row.source === 'report' ? '举报' : row.source }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column v-if="!isNarrow" label="举报详情" min-width="90">
            <template #default="{ row }">
              <div v-if="row.detail || row.contact" class="v-detail">
                <div v-if="row.detail" class="v-detail__text">{{ row.detail }}</div>
                <div v-if="row.contact" class="row-sub mono">联系：{{ row.contact }}</div>
              </div>
              <span v-else class="row-sub">—</span>
            </template>
          </el-table-column>
          <el-table-column prop="ip" label="IP" width="120">
            <template #default="{ row }">
              <span class="mono">{{ row.ip || '—' }}</span>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="80" align="center">
            <template #default="{ row }">
              <el-tag :type="row.reviewed === 1 ? 'success' : 'danger'" size="small" round>
                {{ row.reviewed === 1 ? '已归档' : '待审核' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="反馈 / 通知" min-width="96">
            <template #default="{ row }">
              <div class="v-detail">
                <el-tag
                  v-if="row.feedback_result"
                  size="small"
                  effect="plain"
                  round
                  :type="feedbackTagType(row.feedback_result)"
                >
                  {{ feedbackLabel(row.feedback_result) }}
                </el-tag>
                <span v-else class="row-sub">未回填处理结果</span>
                <span v-if="row.notify_status" class="row-sub">
                  <el-tag size="small" effect="plain" round :type="notifyTagType(row.notify_status)">
                    {{ notifyLabel(row.notify_status) }}
                  </el-tag>
                </span>
              </div>
            </template>
          </el-table-column>
          <el-table-column v-if="!isNarrow" label="备注" min-width="70">
            <template #default="{ row }">
              <span class="row-sub">{{ row.note || '—' }}</span>
            </template>
          </el-table-column>
          <el-table-column label="时间" width="136">
            <template #default="{ row }">
              <span class="mono row-sub">{{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm') }}</span>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="130" fixed="right" align="center">
            <template #default="{ row }">
              <div class="ops">
                <el-tooltip content="回填处理结果" placement="top">
                  <button class="mini-btn" aria-label="回填处理结果" @click="openFeedback(row as ViolationReview)">
                    <el-icon :size="13"><ChatLineSquare /></el-icon>
                  </button>
                </el-tooltip>
                <el-dropdown
                  trigger="click"
                  @command="(cmd: string) => handleViolationCommand(cmd, row as ViolationReview)"
                >
                  <el-button size="small" class="more-btn" aria-label="更多操作">
                    更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                  </el-button>
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item command="review" :icon="CircleCheck" :disabled="row.reviewed === 1"
                        >标记已处理</el-dropdown-item
                      >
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
            <el-empty description="暂无违规记录" />
          </template>
        </el-table>
      </div>

      <!-- 窄屏卡片（≤1200px）：审核/删除操作与桌面一致 -->
      <div v-if="isCompact" class="mobile-cards violation-mobile" aria-label="违规记录卡片列表">
        <TableSkeleton v-if="showSkeleton" :rows="3" :widths="['100%']" />
        <template v-else>
          <div v-for="row in rows" :key="row.id" class="mobile-card violation-card">
            <div class="mobile-card__head">
              <el-checkbox
                :model-value="selectedRows.some((r) => r.id === row.id)"
                aria-label="选择违规记录"
                @change="(v: string | number | boolean) => toggleCardSelect(row as ViolationReview, Boolean(v))"
              />
              <el-tag
                size="small"
                effect="plain"
                round
                :type="row.source === 'batch' ? 'success' : row.source === 'report' ? 'warning' : 'info'"
              >
                {{ row.source === 'report' ? '举报' : row.source }}
              </el-tag>
              <el-tag size="small" effect="plain" round>{{ row.reason || '—' }}</el-tag>
              <span class="spacer"></span>
              <el-tag :type="row.reviewed === 1 ? 'success' : 'danger'" size="small" round>
                {{ row.reviewed === 1 ? '已归档' : '待审核' }}
              </el-tag>
            </div>
            <div v-if="row.uid" class="mobile-card__title mono">短码 {{ row.uid }}</div>
            <div class="mobile-card__url">{{ row.url }}</div>
            <div v-if="row.detail" class="row-sub">{{ row.detail }}</div>
            <div v-if="row.contact" class="row-sub mono">联系：{{ row.contact }}</div>
            <div class="mobile-card__meta">
              <span class="mono">{{ row.ip || '—' }}</span>
              <span class="mono">{{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm') }}</span>
              <span v-if="row.note">备注：{{ row.note }}</span>
            </div>
            <div class="mobile-card__meta">
              <el-tag
                v-if="row.feedback_result"
                size="small"
                effect="plain"
                round
                :type="feedbackTagType(row.feedback_result)"
              >
                {{ feedbackLabel(row.feedback_result) }}
              </el-tag>
              <span v-else class="row-sub">未回填处理结果</span>
              <el-tag
                v-if="row.notify_status"
                size="small"
                effect="plain"
                round
                :type="notifyTagType(row.notify_status)"
              >
                {{ notifyLabel(row.notify_status) }}
              </el-tag>
            </div>
            <div class="mobile-card__ops">
              <el-button size="small" plain @click="openFeedback(row as ViolationReview)">处理结果</el-button>
              <el-dropdown
                trigger="click"
                @command="(cmd: string) => handleViolationCommand(cmd, row as ViolationReview)"
              >
                <el-button size="small" class="more-btn" aria-label="更多操作">
                  更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                </el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item command="review" :icon="CircleCheck" :disabled="row.reviewed === 1"
                      >标记已处理</el-dropdown-item
                    >
                    <el-dropdown-item divided command="remove" :icon="Delete" class="menu-danger"
                      >删除</el-dropdown-item
                    >
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
          </div>
          <el-empty v-if="!isBusy && !rows.length" description="暂无违规记录" />
        </template>
      </div>

      <div class="app-pager">
        <el-pagination
          v-model:current-page="query.page"
          v-model:page-size="query.per_page"
          :total="total"
          :page-sizes="[10, 20, 50]"
          layout="total, sizes, prev, pager, next"
          :disabled="isBusy"
          background
          @current-change="() => loadData()"
          @size-change="
            () => {
              query.page = 1
              loadData()
            }
          "
        />
      </div>
    </section>

    <!-- 举报处理结果回填（P2-2）：对外可见的处理结果与说明，另可选邮件通知 -->
    <el-dialog v-model="feedbackVisible" title="回填处理结果" width="520px" align-center destroy-on-close>
      <el-form label-position="top">
        <el-form-item label="被举报短码 / 地址">
          <div class="feedback-target">
            <span class="mono">{{ feedbackTarget?.uid || '—' }}</span>
            <span class="feedback-target__url">{{ feedbackTarget?.url }}</span>
          </div>
        </el-form-item>
        <el-form-item label="处理结果（举报人可见）">
          <el-radio-group v-model="feedbackForm.result">
            <el-radio v-for="o in FEEDBACK_OPTIONS" :key="o.value" :value="o.value">{{ o.label }}</el-radio>
          </el-radio-group>
        </el-form-item>
        <el-form-item label="处理说明（举报人可见，可选）">
          <el-input
            v-model="feedbackForm.note"
            type="textarea"
            :rows="3"
            maxlength="500"
            show-word-limit
            placeholder="例如：已核实并停止该短链跳转，感谢举报。"
          />
        </el-form-item>
        <el-form-item label="通知举报人">
          <el-checkbox v-model="feedbackForm.notify" :disabled="!canNotifyTarget">
            用邮件通知举报人本次处理结果
          </el-checkbox>
          <p class="feedback-hint">
            <template v-if="!notifyEnabled"
              >后台未配置 SMTP，邮件通知不可用（处理结果仍会保存，举报人可凭查询编号自查）。</template
            >
            <template v-else-if="!canNotifyTarget">举报人未留下可用的邮箱地址，无法邮件通知。</template>
            <template v-else>同一举报 24 小时内只通知一次；发送失败不影响审核结论。</template>
          </p>
        </el-form-item>
        <el-form-item v-if="feedbackTarget?.ticket" label="举报人查询编号">
          <span class="mono">{{ feedbackTarget?.ticket }}</span>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="feedbackVisible = false">取消</el-button>
        <el-button type="primary" :loading="feedbackSaving" @click="submitFeedback">保存处理结果</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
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

.v-url {
  font-size: 12.5px;
  color: var(--dwz-text);
  overflow-wrap: anywhere;
}

.row-sub {
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.v-detail {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.v-detail__text {
  font-size: 12.5px;
  color: var(--dwz-text);
  line-height: 1.55;
  word-break: break-word;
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

.mini-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.mini-btn--danger:hover:not(:disabled) {
  color: var(--dwz-bad);
  border-color: var(--dwz-bad);
  box-shadow: 0 3px 8px rgba(220, 38, 38, 0.14);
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

.feedback-target {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.feedback-target__url {
  font-size: 12px;
  color: var(--dwz-text-dim);
  word-break: break-all;
}

.feedback-hint {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--dwz-text-dim);
  line-height: 1.6;
}
</style>
