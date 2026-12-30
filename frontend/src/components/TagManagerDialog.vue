<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import { createTag, deleteTag, listTags, updateTag, TAG_COLORS, type Tag } from '@/api/tags'
import TagChip from '@/components/TagChip.vue'
import { t } from '@/i18n'

/** 标签管理（v1.40，管理台）：新建、重命名/改色、删除工作区标签。 */
const props = defineProps<{ modelValue: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; changed: [] }>()

const visible = computed({
  get: () => props.modelValue,
  set: (v: boolean) => emit('update:modelValue', v)
})

const tags = ref<Tag[]>([])
const loading = ref(false)
const newName = ref('')
const newColor = ref('')
const creating = ref(false)
const editingId = ref<number | null>(null)
const editName = ref('')
const editColor = ref('')
const saving = ref(false)

function colorLabel(color?: string): string {
  const found = TAG_COLORS.find((c) => c.value === (color || ''))
  return t(found?.label ?? '默认')
}

async function load() {
  loading.value = true
  try {
    const rows = await listTags()
    tags.value = Array.isArray(rows) ? rows : []
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('加载标签失败'))
  } finally {
    loading.value = false
  }
}

watch(
  visible,
  (v) => {
    if (v) void load()
  },
  { immediate: true }
)

async function handleCreate() {
  const name = newName.value.trim()
  if (!name) {
    ElMessage.warning(t('请输入标签名称'))
    return
  }
  creating.value = true
  try {
    await createTag({ name, color: newColor.value })
    ElMessage.success(t('标签已创建'))
    newName.value = ''
    await load()
    emit('changed')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('创建标签失败'))
  } finally {
    creating.value = false
  }
}

function startEdit(row: Tag) {
  editingId.value = row.id
  editName.value = row.name
  editColor.value = row.color || ''
}

function cancelEdit() {
  editingId.value = null
  editName.value = ''
  editColor.value = ''
}

async function handleSave(row: Tag) {
  const name = editName.value.trim()
  if (!name) {
    ElMessage.warning(t('请输入标签名称'))
    return
  }
  saving.value = true
  try {
    await updateTag(row.id, { name, color: editColor.value })
    ElMessage.success(t('标签已更新'))
    cancelEdit()
    await load()
    emit('changed')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('更新标签失败'))
  } finally {
    saving.value = false
  }
}

async function handleDelete(row: Tag) {
  try {
    await ElMessageBox.confirm(
      t('确定删除标签「{name}」吗？删除标签只会解除与短链的关联，不会删除短链。', { name: row.name }),
      t('删除标签'),
      { type: 'warning', confirmButtonText: t('删除'), cancelButtonText: t('取消') }
    )
  } catch {
    return
  }
  try {
    await deleteTag(row.id)
    ElMessage.success(t('标签已删除'))
    if (editingId.value === row.id) cancelEdit()
    await load()
    emit('changed')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('删除标签失败'))
  }
}
</script>

<template>
  <el-dialog
    v-model="visible"
    :title="t('标签管理')"
    width="660px"
    :close-on-click-modal="false"
    destroy-on-close
    data-testid="tag-manager-dialog"
  >
    <p class="tag-manager__hint">
      {{ t('标签在工作区内共享；删除标签只会解除与短链的关联，不会删除短链。') }}
    </p>
    <div class="tag-create">
      <el-input
        v-model="newName"
        :placeholder="t('新标签名称（最多 32 个字符）')"
        maxlength="32"
        show-word-limit
        data-testid="tag-manager-name"
        :aria-label="t('新标签名称')"
        @keyup.enter="handleCreate"
      />
      <el-select
        v-model="newColor"
        class="tag-color-select"
        :aria-label="t('标签颜色')"
        data-testid="tag-manager-color"
      >
        <el-option v-for="c in TAG_COLORS" :key="c.value" :label="t(c.label)" :value="c.value" />
      </el-select>
      <el-button type="primary" :loading="creating" data-testid="tag-manager-create" @click="handleCreate">
        {{ t('新建标签') }}
      </el-button>
    </div>
    <el-table v-loading="loading" :data="tags" class="tag-table" data-testid="tag-manager-table">
      <el-table-column :label="t('标签')" min-width="150">
        <template #default="{ row }">
          <el-input
            v-if="editingId === row.id"
            v-model="editName"
            size="small"
            maxlength="32"
            :aria-label="t('标签名称')"
            :data-testid="`tag-edit-name-${row.id}`"
            @keyup.enter="handleSave(row as Tag)"
          />
          <TagChip v-else :color="row.color">{{ row.name }}</TagChip>
        </template>
      </el-table-column>
      <el-table-column :label="t('颜色')" width="120">
        <template #default="{ row }">
          <el-select v-if="editingId === row.id" v-model="editColor" size="small" :aria-label="t('标签颜色')">
            <el-option v-for="c in TAG_COLORS" :key="c.value" :label="t(c.label)" :value="c.value" />
          </el-select>
          <span v-else class="tag-color-label">{{ colorLabel(row.color) }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="t('关联短链')" width="96" align="right">
        <template #default="{ row }">
          <span class="mono">{{ row.link_count ?? 0 }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="t('操作')" width="160" align="center">
        <template #default="{ row }">
          <template v-if="editingId === row.id">
            <el-button size="small" type="primary" :loading="saving" @click="handleSave(row as Tag)">
              {{ t('保存') }}
            </el-button>
            <el-button size="small" @click="cancelEdit">{{ t('取消') }}</el-button>
          </template>
          <template v-else>
            <el-button
              size="small"
              text
              type="primary"
              :data-testid="`tag-edit-${row.id}`"
              @click="startEdit(row as Tag)"
            >
              {{ t('编辑') }}
            </el-button>
            <el-button
              size="small"
              text
              type="danger"
              :data-testid="`tag-delete-${row.id}`"
              @click="handleDelete(row as Tag)"
            >
              {{ t('删除') }}
            </el-button>
          </template>
        </template>
      </el-table-column>
      <template #empty>
        <el-empty :description="t('暂无标签')" :image-size="60" />
      </template>
    </el-table>
    <template #footer>
      <el-button @click="visible = false">{{ t('关闭') }}</el-button>
    </template>
  </el-dialog>
</template>

<style scoped>
.tag-manager__hint {
  margin: 0 0 12px;
  color: var(--el-text-color-secondary);
  font-size: 12.5px;
  line-height: 1.6;
}
.tag-create {
  display: flex;
  gap: 8px;
  align-items: center;
  margin-bottom: 14px;
  flex-wrap: wrap;
}
.tag-create .el-input {
  flex: 1 1 220px;
}
.tag-color-select {
  width: 110px;
}
.tag-color-label {
  color: var(--el-text-color-regular);
  font-size: 12.5px;
}
@media (max-width: 640px) {
  .tag-create {
    align-items: stretch;
  }
  .tag-color-select {
    width: 100%;
  }
}
</style>
