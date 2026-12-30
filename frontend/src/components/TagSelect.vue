<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { createTag, listTags, type Tag } from '@/api/tags'
import { createMemberTag, listMemberTags } from '@/member/api'

/**
 * 多标签选择器（v1.40）：管理台与会员端共用。
 * - 支持从工作区标签池多选；
 * - allow-create 时可直接输入新标签名并即时创建（重名复用已有标签）；
 * - 颜色仅作用在选项圆点/列表胶囊上，不产生内联样式。
 */
const props = withDefaults(
  defineProps<{
    modelValue: number[]
    scope?: 'admin' | 'member'
    placeholder?: string
    ariaLabel?: string
    max?: number
    allowCreate?: boolean
    disabled?: boolean
  }>(),
  {
    scope: 'admin',
    placeholder: '选择标签',
    ariaLabel: '标签',
    max: 20,
    allowCreate: true,
    disabled: false
  }
)

const emit = defineEmits<{
  'update:modelValue': [value: number[]]
  created: [tag: Tag]
  changed: []
}>()

const options = ref<Tag[]>([])
const selected = ref<Array<number | string>>([...(props.modelValue || [])])
const loading = ref(false)
const creating = ref(false)

async function fetchTags(): Promise<Tag[]> {
  const rows = props.scope === 'member' ? await listMemberTags() : await listTags()
  return Array.isArray(rows) ? rows : []
}

async function loadOptions() {
  loading.value = true
  try {
    options.value = await fetchTags()
  } catch {
    options.value = []
  } finally {
    loading.value = false
  }
}

function createForScope(name: string): Promise<Tag> {
  return props.scope === 'member' ? createMemberTag({ name }) : createTag({ name })
}

onMounted(() => {
  void loadOptions()
})
watch(
  () => props.scope,
  () => {
    void loadOptions()
  }
)
watch(
  () => props.modelValue,
  (value) => {
    selected.value = [...(value || [])]
  },
  { deep: true }
)

async function handleChange(values: Array<number | string>) {
  const ids: number[] = []
  const newNames: string[] = []
  for (const raw of values || []) {
    if (typeof raw === 'number') {
      ids.push(raw)
      continue
    }
    const name = String(raw).trim()
    if (!name) continue
    const existing = options.value.find((t) => t.name.toLowerCase() === name.toLowerCase())
    if (existing) {
      ids.push(existing.id)
      continue
    }
    newNames.push(name)
  }
  if (newNames.length) {
    creating.value = true
    for (const name of newNames) {
      try {
        const tag = await createForScope(name)
        options.value = [...options.value, tag]
        ids.push(tag.id)
        emit('created', tag)
      } catch (err) {
        // 同名并发创建（或管理员刚建过）时，重新拉取并复用已有标签。
        try {
          options.value = await fetchTags()
          const match = options.value.find((t) => t.name.toLowerCase() === name.toLowerCase())
          if (match) {
            ids.push(match.id)
            continue
          }
        } catch {
          /* fall through to the error message */
        }
        ElMessage.error(err instanceof Error ? err.message : '创建标签失败')
      }
    }
    creating.value = false
  }
  const unique = Array.from(new Set(ids))
  if (unique.length > props.max) {
    ElMessage.warning(`每条短链最多添加 ${props.max} 个标签`)
    unique.splice(props.max)
  }
  selected.value = unique
  emit('update:modelValue', unique)
  emit('changed')
}

defineExpose({ reload: loadOptions })
</script>

<template>
  <el-select
    v-model="selected"
    multiple
    filterable
    collapse-tags
    collapse-tags-tooltip
    :allow-create="allowCreate"
    :default-first-option="allowCreate"
    :clearable="!disabled"
    :disabled="disabled || creating"
    :loading="loading"
    :placeholder="placeholder"
    :aria-label="ariaLabel"
    class="tag-select"
    @change="handleChange"
  >
    <el-option v-for="tag in options" :key="tag.id" :label="tag.name" :value="tag.id">
      <span class="tag-option">
        <span class="tag-dot" :class="`tag-dot--${tag.color || 'default'}`" aria-hidden="true"></span>
        {{ tag.name }}
      </span>
    </el-option>
  </el-select>
</template>

<style scoped>
.tag-option {
  display: inline-flex;
  align-items: center;
  gap: 7px;
}
.tag-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--el-color-info-light-5, #c0c4cc);
  flex: none;
}
.tag-dot--blue {
  background: #3b82f6;
}
.tag-dot--green {
  background: #22c55e;
}
.tag-dot--orange {
  background: #f97316;
}
.tag-dot--red {
  background: #ef4444;
}
.tag-dot--purple {
  background: #8b5cf6;
}
.tag-dot--cyan {
  background: #06b6d4;
}
.tag-dot--pink {
  background: #ec4899;
}
.tag-dot--gray {
  background: #6b7280;
}
</style>
