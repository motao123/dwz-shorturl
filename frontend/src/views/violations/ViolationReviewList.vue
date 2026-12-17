<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useResponsive } from '@/composables/useResponsive'
import { ElMessage } from 'element-plus/es/components/message/index'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import { Search, Delete, CircleCheck } from '@element-plus/icons-vue'
import dayjs from 'dayjs'
import {
  listViolations,
  markViolationReviewed,
  removeViolation,
  batchMarkViolationsReviewed,
  batchRemoveViolations,
  type ViolationReview,
  type Reviewed
} from '@/api/violations'
import TableSkeleton from '@/components/TableSkeleton.vue'

const { isMobile } = useResponsive()

/** 首屏加载：仅此时展示骨架屏 */
const loading = ref(false)
/** 静默刷新：翻页/筛选时不遮罩，仅顶部细进度条 */
const refreshing = ref(false)
/** 首次加载是否完成，作为骨架屏与内容的切换开关 */
const initialized = ref(false)
const rows = ref<ViolationReview[]>([])
const total = ref(0)
const selectedRows = ref<ViolationReview[]>([])
const selectedIds = computed(() => selectedRows.value.map((r) => r.id))

/** 骨架行数取 page-size，尺寸与真实表格一致，避免 CLS */
const skeletonRows = computed(() => Math.min(query.per_page || 20, 20))
/** 骨架列宽与真实列（目标地址 / 命中原因 / 来源 / IP / 状态 / 备注 / 时间 / 操作）对齐 */
const skeletonWidths = ['44px', 'minmax(240px, 1fr)', 'minmax(130px, 1fr)', 'minmax(150px, 1fr)', '70px', '110px', '70px', '100px', '140px', '110px']

const showSkeleton = computed(() => loading.value && !initialized.value)
const isBusy = computed(() => loading.value || refreshing.value)

const query = reactive({ page: 1, per_page: 20, keyword: '', reviewed: '' as Reviewed | '' })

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
    await ElMessageBox.confirm('确定删除该条违规记录吗？该操作不可撤销。', '删除确认', {
      confirmButtonText: '删除',
      cancelButtonText: '取消',
      type: 'warning'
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
    await ElMessageBox.confirm(
      `确定删除选中的 ${selectedIds.value.length} 条违规记录吗？该操作不可撤销。`,
      '批量删除确认',
      { confirmButtonText: '删除', cancelButtonText: '取消', type: 'warning' }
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

onMounted(() => loadData(false))
</script>

<template>
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">
          违规审核
          <small>VIOLATIONS · 被拦截链接的待审清单</small>
        </h1>
        <p class="app-page__desc">共 {{ total }} 条记录</p>
      </div>
    </div>

    <section class="app-card">
      <div class="app-toolbar">
        <el-input
          v-model="query.keyword"
          placeholder="搜索链接 / 原因"
          :prefix-icon="Search"
          clearable
          style="width: 260px"
          @keyup.enter="() => { query.page = 1; loadData() }"
          @clear="() => { query.page = 1; loadData() }"
        />
        <el-select
          v-model="query.reviewed"
          placeholder="状态"
          clearable
          style="width: 130px"
          @change="() => { query.page = 1; loadData() }"
        >
          <el-option label="待审核" :value="0" />
          <el-option label="已归档" :value="1" />
        </el-select>
        <el-button type="primary" :icon="Search" @click="query.page = 1; loadData()">查询</el-button>
        <template v-if="selectedIds.length">
          <el-button type="primary" plain :icon="CircleCheck" @click="handleBatchReview">
            批量归档 ({{ selectedIds.length }})
          </el-button>
          <el-button type="danger" plain :icon="Delete" @click="handleBatchRemove">
            批量删除
          </el-button>
        </template>
      </div>

      <div v-if="!isMobile" class="app-table-wrap dwz-silent" :class="{ 'is-loading': showSkeleton }">
        <!-- 首屏骨架：行数取 page-size，尺寸与真实表格一致，避免 CLS -->
        <TableSkeleton v-if="showSkeleton" :rows="skeletonRows" :widths="skeletonWidths" />
        <!-- 静默刷新指示：翻页/筛选不再整表遮罩 -->
        <span v-if="refreshing" class="dwz-silent__bar" aria-hidden="true" />
        <el-table v-show="!showSkeleton" :data="rows" row-key="id" stripe @selection-change="handleSelectionChange">
          <el-table-column type="selection" width="44" />
          <el-table-column label="目标地址 / 被举报短码" min-width="300">
            <template #default="{ row }">
              <span class="v-url">{{ row.url }}</span>
              <div v-if="row.uid" class="row-sub mono">短码 {{ row.uid }}</div>
            </template>
          </el-table-column>
          <el-table-column prop="reason" label="原因 / 类型" min-width="140">
            <template #default="{ row }">
              <el-tag size="small" effect="plain" round>{{ row.reason || '—' }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="来源" width="90" align="center">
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
          <el-table-column label="举报详情" min-width="180">
            <template #default="{ row }">
              <div v-if="row.detail || row.contact" class="v-detail">
                <div v-if="row.detail" class="v-detail__text">{{ row.detail }}</div>
                <div v-if="row.contact" class="row-sub mono">联系：{{ row.contact }}</div>
              </div>
              <span v-else class="row-sub">—</span>
            </template>
          </el-table-column>
          <el-table-column prop="ip" label="IP" width="130">
            <template #default="{ row }">
              <span class="mono">{{ row.ip || '—' }}</span>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="90" align="center">
            <template #default="{ row }">
              <el-tag :type="row.reviewed === 1 ? 'success' : 'danger'" size="small" round>
                {{ row.reviewed === 1 ? '已归档' : '待审核' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="备注" min-width="120">
            <template #default="{ row }">
              <span class="row-sub">{{ row.note || '—' }}</span>
            </template>
          </el-table-column>
          <el-table-column label="时间" width="170">
            <template #default="{ row }">
              <span class="mono row-sub">{{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm') }}</span>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="120" fixed="right" align="center">
            <template #default="{ row }">
              <div class="ops">
                <el-tooltip content="标记已审" placement="top">
                  <button class="mini-btn" aria-label="标记已处理" :disabled="row.reviewed === 1" @click="handleReview(row as ViolationReview)">
                    <el-icon :size="13"><CircleCheck /></el-icon>
                  </button>
                </el-tooltip>
                <el-tooltip content="删除" placement="top">
                  <button class="mini-btn mini-btn--danger" aria-label="删除违规记录" @click="handleRemove(row as ViolationReview)">
                    <el-icon :size="13"><Delete /></el-icon>
                  </button>
                </el-tooltip>
              </div>
            </template>
          </el-table-column>
          <template #empty>
            <el-empty description="暂无违规记录" />
          </template>
        </el-table>
      </div>

      <!-- 移动端卡片：审核/删除操作与桌面一致 -->
      <div v-if="isMobile" class="mobile-cards violation-mobile" aria-label="违规记录卡片列表">
        <TableSkeleton v-if="showSkeleton" :rows="3" :widths="['100%']" />
        <template v-else>
          <div v-for="row in rows" :key="row.id" class="mobile-card violation-card">
            <div class="mobile-card__head">
              <el-checkbox
                :model-value="selectedRows.some((r) => r.id === row.id)"
                aria-label="选择违规记录"
                @change="(v: string | number | boolean) => toggleCardSelect(row as ViolationReview, Boolean(v))"
              />
              <el-tag size="small" effect="plain" round :type="row.source === 'batch' ? 'success' : row.source === 'report' ? 'warning' : 'info'">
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
            <div class="mobile-card__ops">
              <el-button size="small" type="primary" plain :disabled="row.reviewed === 1" @click="handleReview(row as ViolationReview)">标记已审</el-button>
              <el-button size="small" type="danger" plain @click="handleRemove(row as ViolationReview)">删除</el-button>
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
          @size-change="() => { query.page = 1; loadData() }"
        />
      </div>
    </section>
  </div>
</template>

<style scoped>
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
  gap: 6px;
  justify-content: center;
}
</style>
