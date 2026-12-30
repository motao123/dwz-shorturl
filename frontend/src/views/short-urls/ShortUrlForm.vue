<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import type { FormRules, FormInstance } from 'element-plus'
import { Link } from '@element-plus/icons-vue'
import dayjs from 'dayjs'
import {
  createShortUrl,
  updateShortUrl,
  listUTMPresets,
  createUTMPreset,
  uploadOGImage,
  type ShortUrl,
  type ShortUrlPayload,
  type UTMPreset,
  type LinkPixel
} from '@/api/short-urls'
import { getActiveDomains, type ActiveDomain } from '@/api/domains'
import { URL_CATEGORIES } from '@/utils/constants'
import { buildUTMUrl } from '@/utils/utm'
import TagSelect from '@/components/TagSelect.vue'
import { t } from '@/i18n'

interface Props {
  modelValue: boolean
  /** 传入则为编辑模式 */
  editing?: ShortUrl | null
}

const props = withDefaults(defineProps<Props>(), { editing: null })
const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  saved: []
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (v: boolean) => emit('update:modelValue', v)
})

const isEdit = computed(() => Boolean(props.editing))
const formRef = ref<FormInstance>()
const submitting = ref(false)

const activeDomains = ref<ActiveDomain[]>([])

async function loadActiveDomains() {
  try {
    const res = await getActiveDomains()
    activeDomains.value = Array.isArray(res) ? res : []
  } catch {
    activeDomains.value = []
  }
}

onMounted(() => {
  loadActiveDomains()
  loadUtmPresets()
})

interface FormState {
  long_url: string
  uid: string
  title: string
  category_id: number | null
  expire_days: number | null
  status: 0 | 1
  domain_id: number | null
  password: string
  /** 生效时间（YYYY-MM-DD HH:MM:SS），空 = 立即生效 */
  start_at: string
  /** 最大访问次数原始输入（空 = 不限；1 = 一次性） */
  max_visits: string
  /** 查询参数透传（v1.19） */
  forward_query: boolean
  /** 额外路径转发（v1.28）：/<短码>/<额外路径> 追加到目标 */
  forward_path: boolean
  /** Open Graph 链接预览（v1.19） */
  og_title: string
  og_description: string
  og_image: string
  /** 转化追踪（v1.21） */
  conv_track: boolean
  /** 跳转中间页与图片像素（v1.31） */
  interstitial_enabled: boolean
  interstitial_title: string
  interstitial_message: string
  interstitial_delay: number
  pixels: LinkPixel[]
  /** 内部备注（v1.32）：仅管理台可见 */
  notes: string
  /** 标签 ID（v1.40）：编辑时始终提交当前选中的完整集合 */
  tag_ids: number[]
}

const form = reactive<FormState>({
  long_url: '',
  uid: '',
  title: '',
  category_id: null,
  expire_days: null,
  status: 1,
  domain_id: null,
  password: '',
  start_at: '',
  max_visits: '',
  forward_query: false,
  forward_path: false,
  og_title: '',
  og_description: '',
  og_image: '',
  conv_track: false,
  interstitial_enabled: false,
  interstitial_title: '',
  interstitial_message: '',
  interstitial_delay: 3,
  pixels: [],
  notes: '',
  tag_ids: []
})

function addPixel() {
  if (form.pixels.length >= 10) {
    ElMessage.warning('像素追踪最多配置 10 个')
    return
  }
  form.pixels.push({ type: 'meta', id: '' })
}

/* ---------------- UTM 构建器（v1.19） ---------------- */
const showUtm = ref(false)
const utmSource = ref('')
const utmMedium = ref('')
const utmCampaign = ref('')
const utmTerm = ref('')
const utmContent = ref('')

function applyUtm() {
  try {
    form.long_url = buildUTMUrl(form.long_url, {
      source: utmSource.value,
      medium: utmMedium.value,
      campaign: utmCampaign.value,
      term: utmTerm.value,
      content: utmContent.value
    })
    ElMessage.success('已把 UTM 参数写入目标 URL')
  } catch (err) {
    ElMessage.warning(err instanceof Error ? err.message : '无法生成 UTM 链接')
  }
}

/* ---------------- UTM 预设模板（v1.20，工作区共享） ---------------- */
const utmPresets = ref<UTMPreset[]>([])
const utmPresetSel = ref<number | null>(null)
const utmSaving = ref(false)

async function loadUtmPresets() {
  try {
    const res = await listUTMPresets()
    utmPresets.value = Array.isArray(res) ? res : []
  } catch {
    utmPresets.value = []
  }
}

function applyUtmPreset(id: number | null | undefined) {
  if (!id) return
  const preset = utmPresets.value.find((p) => p.id === id)
  if (!preset) return
  utmSource.value = preset.source
  utmMedium.value = preset.medium
  utmCampaign.value = preset.campaign
  utmTerm.value = preset.term
  utmContent.value = preset.content
  ElMessage.success(`已套用 UTM 预设：${preset.name}`)
}

async function saveUtmPreset() {
  if (
    !utmSource.value.trim() &&
    !utmMedium.value.trim() &&
    !utmCampaign.value.trim() &&
    !utmTerm.value.trim() &&
    !utmContent.value.trim()
  ) {
    ElMessage.warning('请先填写至少一个 UTM 参数')
    return
  }
  let name = ''
  try {
    const res = await ElMessageBox.prompt('给当前 UTM 参数组合起个名字，保存为工作区共享预设', '保存 UTM 预设', {
      confirmButtonText: '保存',
      cancelButtonText: '取消',
      inputPlaceholder: '例如：双十二活动 / 邮件推广',
      inputValidator: (v: string) => (v && v.trim() ? true : '名称不能为空')
    })
    name = String(res.value || '').trim()
  } catch {
    return
  }
  if (!name) return
  utmSaving.value = true
  try {
    const created = await createUTMPreset({
      name,
      source: utmSource.value.trim(),
      medium: utmMedium.value.trim(),
      campaign: utmCampaign.value.trim(),
      term: utmTerm.value.trim(),
      content: utmContent.value.trim()
    })
    utmPresets.value = [created, ...utmPresets.value]
    utmPresetSel.value = created.id
    ElMessage.success(`UTM 预设已保存：${name}`)
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '保存 UTM 预设失败')
  } finally {
    utmSaving.value = false
  }
}

/* ---------------- OG 预览图片本地上传（v1.20） ---------------- */
const ogUploading = ref(false)
const ogFileInput = ref<HTMLInputElement | null>(null)

function triggerOgUpload() {
  ogFileInput.value?.click()
}

async function onOgFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  if (!['image/png', 'image/jpeg', 'image/webp', 'image/gif'].includes(file.type)) {
    ElMessage.warning('仅支持 PNG / JPEG / WebP / GIF 图片')
    return
  }
  if (file.size > 512 * 1024) {
    ElMessage.warning('图片不能超过 512 KB')
    return
  }
  ogUploading.value = true
  try {
    const dataUrl = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader()
      reader.onload = () => resolve(String(reader.result || ''))
      reader.onerror = () => reject(new Error('读取图片失败'))
      reader.readAsDataURL(file)
    })
    const res = await uploadOGImage(dataUrl)
    form.og_image = res.url
    ElMessage.success('预览图片已上传并填入地址')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '上传预览图片失败')
  } finally {
    ogUploading.value = false
  }
}

/** 编辑打开时的原始值，用于判断用户是否改动（实现三态更新） */
const origStartAt = ref('')
const origMaxVisits = ref('')

/** 编辑模式的密码策略：keep=不修改 set=设置新密码 clear=清除密码 */
const passwordMode = ref<'keep' | 'set' | 'clear'>('keep')

/** -1 作为「永久有效」的选择器哨兵值；-2 仅编辑模式使用，表示「不修改」 */
const EXPIRE_UNCHANGED = -2
const expireOptions = [
  { label: '永久有效', value: -1 },
  { label: '1 天', value: 1 },
  { label: '7 天', value: 7 },
  { label: '30 天', value: 30 },
  { label: '90 天', value: 90 },
  { label: '180 天', value: 180 },
  { label: '1 年', value: 365 }
]

/** 有效期下拉当前选中值（与 form.expire_days 分离，-2 不修改 不写入 form） */
const expireSel = ref(-1)

/** 编辑模式是否改动过有效期；未改动时提交 payload 省略 expire_days，避免把原有有效期清成永久 */
const expireChanged = ref(false)

function setExpireSel(v: number) {
  if (v === EXPIRE_UNCHANGED) return // 保持 form.expire_days 原值，提交时省略该字段
  expireChanged.value = true
  expireSel.value = v
  form.expire_days = v === -1 ? null : v
}

const urlValidator = (_: unknown, value: string, callback: (err?: Error) => void) => {
  if (!value) return callback(new Error('请输入目标 URL'))
  try {
    const u = new URL(value)
    if (!['http:', 'https:'].includes(u.protocol)) {
      return callback(new Error('仅支持 http / https 链接'))
    }
  } catch {
    return callback(new Error('URL 格式不正确'))
  }
  callback()
}

// v1.27 自定义短码规则：3-16 位小写字母/数字/连字符/下划线，以字母或数字开头；
// 顶层保留路径（admin、member、api…）不可用，与后端校验保持一致。
const RESERVED_SHORT_CODES = new Set([
  'admin',
  'api',
  'assets',
  'backend',
  'bio',
  'deploy',
  'docs',
  'frontend',
  'health',
  'includes',
  'logs',
  'media',
  'member',
  'metrics',
  'migrations',
  'ops',
  'public',
  'scim',
  'site'
])

const rules: FormRules = {
  long_url: [{ required: true, validator: urlValidator, trigger: 'blur' }],
  uid: [
    {
      validator: (_rule: unknown, value: string, callback: (err?: Error) => void) => {
        const v = String(value ?? '').trim()
        // 编辑态短码不可改（也不提交），历史短链可能沿用旧版合法但与保留路径同名的短码，
        // 因此只校验新建场景。
        if (isEdit.value || !v) return callback()
        // v1.28：1-3 段、每段 3-16 位，如 spring-sale 或 promo/2026
        if (!/^[a-z0-9][a-z0-9_-]{2,15}(\/[a-z0-9][a-z0-9_-]{2,15}){0,2}$/.test(v)) {
          return callback(new Error('短码需为 1-3 段、每段 3-16 位小写字母、数字、连字符或下划线，且以字母或数字开头'))
        }
        if (RESERVED_SHORT_CODES.has(v.split('/')[0])) {
          return callback(new Error('该短码为系统保留路径，请更换'))
        }
        callback()
      },
      trigger: 'blur'
    }
  ],
  title: [{ max: 255, message: '标题不能超过 255 个字符', trigger: 'blur' }],
  max_visits: [
    {
      validator: (_rule: unknown, value: string, callback: (err?: Error) => void) => {
        const v = String(value ?? '').trim()
        if (v === '') return callback()
        if (!/^\d+$/.test(v) || Number(v) < 1 || Number(v) > 1000000) {
          return callback(new Error('最大访问次数需为 1-1000000 的整数'))
        }
        callback()
      },
      trigger: 'blur'
    }
  ]
}

/* ---------------- 场景模板（v1.30）：一键预填常用选项 ---------------- */
interface LinkTemplate {
  key: string
  label: string
  desc: string
}

const linkTemplates: LinkTemplate[] = [
  {
    key: 'campaign',
    label: '活动投放',
    desc: '已预填：7 天有效、参数透传、转化追踪，并打开 UTM 构建器（可补充 utm_source / campaign）'
  },
  { key: 'sms', label: '短信触达', desc: '已预填：30 天有效、关闭参数透传，保持短信短链干净可读' },
  { key: 'offline', label: '线下二维码', desc: '已预填：永久有效、关闭参数透传，适合海报、桌卡等长期物料' },
  { key: 'content', label: '内容分享', desc: '已预填：永久有效、开启参数透传，适合公众号与社媒内容' }
]
const activeTemplate = ref('')
const activeTemplateDesc = computed(() => linkTemplates.find((tpl) => tpl.key === activeTemplate.value)?.desc ?? '')

function applyLinkTemplate(key: string) {
  activeTemplate.value = key
  if (key === 'campaign') {
    setExpireSel(7)
    form.forward_query = true
    form.conv_track = true
    showUtm.value = true
    if (!utmMedium.value) utmMedium.value = 'cpc'
  } else if (key === 'sms') {
    setExpireSel(30)
    form.forward_query = false
    form.conv_track = false
  } else if (key === 'offline') {
    setExpireSel(-1)
    form.forward_query = false
    form.conv_track = false
  } else if (key === 'content') {
    setExpireSel(-1)
    form.forward_query = true
    form.conv_track = false
  }
  ElMessage.success('已套用场景模板，可按需继续调整')
}

function resetForm() {
  form.long_url = ''
  form.uid = ''
  form.title = ''
  form.category_id = null
  form.expire_days = null
  form.status = 1
  form.domain_id = null
  form.password = ''
  form.start_at = ''
  form.max_visits = ''
  form.forward_query = false
  form.forward_path = false
  form.og_title = ''
  form.og_description = ''
  form.og_image = ''
  form.conv_track = false
  form.interstitial_enabled = false
  form.interstitial_title = ''
  form.interstitial_message = ''
  form.interstitial_delay = 3
  form.pixels = []
  form.notes = ''
  form.tag_ids = []
  showUtm.value = false
  origStartAt.value = ''
  origMaxVisits.value = ''
  passwordMode.value = 'keep'
  expireSel.value = -1
  expireChanged.value = false
  activeTemplate.value = ''
  utmSource.value = ''
  utmMedium.value = ''
  utmCampaign.value = ''
  utmTerm.value = ''
  utmContent.value = ''
  utmPresetSel.value = null
  formRef.value?.clearValidate()
}

watch(visible, (v) => {
  if (!v) return
  if (props.editing) {
    form.long_url = props.editing.long_url
    form.uid = props.editing.uid
    form.title = props.editing.title ?? ''
    form.category_id = props.editing.category_id
    // 回填当前有效期：永久 → 永久；剩余天数能精确匹配选项 → 该天数；否则 → 不修改
    expireChanged.value = false
    expireSel.value = -1
    form.expire_days = null
    if (props.editing.expire_at) {
      const remainingDays = Math.round((new Date(props.editing.expire_at).getTime() - Date.now()) / 86400000)
      const matched = expireOptions.find((o) => o.value !== -1 && o.value === remainingDays)
      if (matched) {
        expireSel.value = matched.value
        form.expire_days = matched.value
        expireChanged.value = true
      } else {
        expireSel.value = EXPIRE_UNCHANGED
      }
    }
    // status: 仅 1=启用，其余（禁用/已过期）都按不可用展示为「禁用」，避免编辑过期链接被静默改为启用
    form.status = props.editing.status === 1 ? 1 : 0
    form.domain_id = props.editing.domain_id ?? null
    // 密码：默认「不修改」，仅当用户显式选择设置/清除时才随提交发送
    form.password = ''
    passwordMode.value = props.editing.has_password ? 'keep' : 'keep'
    form.start_at = props.editing.start_at ? dayjs(props.editing.start_at).format('YYYY-MM-DD HH:mm:ss') : ''
    form.max_visits = props.editing.max_visits ? String(props.editing.max_visits) : ''
    form.forward_query = Boolean(props.editing.forward_query)
    form.forward_path = Boolean(props.editing.forward_path)
    form.og_title = props.editing.og_title ?? ''
    form.og_description = props.editing.og_description ?? ''
    form.og_image = props.editing.og_image ?? ''
    form.conv_track = Boolean(props.editing.conv_track)
    form.interstitial_enabled = Boolean(props.editing.interstitial_enabled)
    form.interstitial_title = props.editing.interstitial_title ?? ''
    form.interstitial_message = props.editing.interstitial_message ?? ''
    form.interstitial_delay =
      Number(props.editing.interstitial_delay) > 0 ? Number(props.editing.interstitial_delay) : 3
    form.pixels = (props.editing.pixels ?? []).map((px) => ({ ...px }))
    form.notes = props.editing.notes ?? ''
    form.tag_ids = (props.editing.tags ?? []).map((tg) => tg.id)
    origStartAt.value = form.start_at
    origMaxVisits.value = form.max_visits
  } else {
    resetForm()
  }
})

async function handleSubmit() {
  if (!formRef.value) return
  try {
    await formRef.value.validate()
  } catch {
    return
  }

  submitting.value = true
  try {
    const payload: ShortUrlPayload = {
      long_url: form.long_url.trim(),
      title: form.title.trim() || undefined,
      category_id: form.category_id,
      forward_query: form.forward_query,
      forward_path: form.forward_path,
      og_title: form.og_title.trim(),
      og_description: form.og_description.trim(),
      og_image: form.og_image.trim(),
      conv_track: form.conv_track,
      interstitial_enabled: form.interstitial_enabled,
      interstitial_title: form.interstitial_title.trim(),
      interstitial_message: form.interstitial_message.trim(),
      interstitial_delay: form.interstitial_delay,
      pixels: form.pixels.map((px) =>
        px.type === 'custom'
          ? { type: px.type, url: (px.url ?? '').trim() }
          : { type: px.type, id: (px.id ?? '').trim() }
      ),
      notes: form.notes.trim(),
      tag_ids: form.tag_ids
    }
    // 编辑模式未改动有效期时省略 expire_days，后端保持原有效期不变
    if (!(isEdit.value && !expireChanged.value)) {
      payload.expire_days = form.expire_days
    }
    // 生效时间 / 最大访问次数：新建有值才带；编辑仅发送改动后的值，
    // 清空分别发送 "" 与 0（后端按三态处理：省略=不修改）。
    if (!isEdit.value) {
      if (form.start_at) payload.start_at = form.start_at
      if (form.max_visits.trim()) payload.max_visits = Number(form.max_visits.trim())
    } else {
      if (form.start_at !== origStartAt.value) payload.start_at = form.start_at
      if (form.max_visits.trim() !== origMaxVisits.value) {
        payload.max_visits = form.max_visits.trim() ? Number(form.max_visits.trim()) : 0
      }
    }
    if (isEdit.value) {
      // 密码：仅当用户显式选择「设置/清除」时才发送，避免误清
      if (passwordMode.value === 'set' && form.password) {
        payload.password = form.password
      } else if (passwordMode.value === 'clear') {
        payload.password = ''
      }
    } else if (form.password) {
      payload.password = form.password
    }
    if (isEdit.value && props.editing) {
      payload.status = form.status
      await updateShortUrl(props.editing.id, payload)
      ElMessage.success('短链已更新')
    } else {
      if (form.uid.trim()) payload.uid = form.uid.trim()
      if (form.domain_id) payload.domain_id = form.domain_id
      await createShortUrl(payload)
      ElMessage.success('短链创建成功')
    }
    visible.value = false
    emit('saved')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : isEdit.value ? '更新失败' : '创建失败')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <el-dialog
    v-model="visible"
    :title="isEdit ? '编辑短链' : '新建短链'"
    width="560px"
    :close-on-click-modal="false"
    destroy-on-close
  >
    <el-form ref="formRef" :model="form" :rules="rules" label-position="top" @submit.prevent>
      <div v-if="!isEdit" class="tpl-panel" data-testid="link-templates">
        <div class="tpl-panel__head">
          <span class="tpl-panel__label">场景模板</span>
          <span class="tpl-panel__hint">一键预填常用选项，仍可手动修改</span>
        </div>
        <div class="tpl-panel__chips">
          <button
            v-for="tpl in linkTemplates"
            :key="tpl.key"
            type="button"
            class="tpl-chip"
            :class="{ 'tpl-chip--active': activeTemplate === tpl.key }"
            :data-testid="`link-tpl-${tpl.key}`"
            @click="applyLinkTemplate(tpl.key)"
          >
            {{ tpl.label }}
          </button>
        </div>
        <p v-if="activeTemplateDesc" class="tpl-panel__desc" data-testid="link-tpl-desc">{{ activeTemplateDesc }}</p>
      </div>

      <el-form-item label="目标 URL" prop="long_url" required>
        <el-input v-model="form.long_url" placeholder="https://example.com/very/long/path" clearable :maxlength="2048">
          <template #prefix
            ><el-icon><Link /></el-icon
          ></template>
        </el-input>
        <div class="utm-bar">
          <el-button link type="primary" size="small" data-testid="utm-toggle" @click="showUtm = !showUtm">
            {{ showUtm ? '收起 UTM 参数' : '+ 添加 UTM 参数（来源 / 渠道 / 活动）' }}
          </el-button>
        </div>
        <div v-if="showUtm" class="utm-builder" data-testid="utm-builder">
          <div class="utm-presets">
            <el-select
              v-model="utmPresetSel"
              size="small"
              clearable
              placeholder="套用工作区 UTM 预设"
              data-testid="utm-preset-select"
              @change="applyUtmPreset"
            >
              <el-option v-for="p in utmPresets" :key="p.id" :label="p.name" :value="p.id" />
            </el-select>
            <el-button size="small" :loading="utmSaving" data-testid="utm-preset-save" @click="saveUtmPreset"
              >保存为预设</el-button
            >
          </div>
          <el-input
            v-model="utmSource"
            size="small"
            placeholder="utm_source 来源（如 newsletter）"
            data-testid="utm-source"
          />
          <el-input
            v-model="utmMedium"
            size="small"
            placeholder="utm_medium 渠道（如 email）"
            data-testid="utm-medium"
          />
          <el-input
            v-model="utmCampaign"
            size="small"
            placeholder="utm_campaign 活动（如 spring-sale）"
            data-testid="utm-campaign"
          />
          <el-input v-model="utmTerm" size="small" placeholder="utm_term 关键词（可选）" data-testid="utm-term" />
          <el-input
            v-model="utmContent"
            size="small"
            placeholder="utm_content 内容（可选）"
            data-testid="utm-content"
          />
          <el-button type="primary" size="small" data-testid="utm-apply" @click="applyUtm">写入目标 URL</el-button>
        </div>
      </el-form-item>

      <el-row :gutter="16">
        <el-col :xs="24" :sm="12">
          <el-form-item prop="uid">
            <template #label>
              自定义短码
              <span class="hint mono">可选</span>
            </template>
            <el-input
              v-model="form.uid"
              :disabled="isEdit"
              placeholder="如 spring-sale 或 promo/2026"
              clearable
              :maxlength="50"
              class="mono"
            />
          </el-form-item>
        </el-col>
        <el-col :xs="24" :sm="12">
          <el-form-item label="有效期">
            <el-select v-model="expireSel" placeholder="选择有效期" class="u-w-full" @change="setExpireSel">
              <el-option v-if="isEdit" label="不修改（保留当前有效期）" :value="EXPIRE_UNCHANGED" />
              <el-option v-for="opt in expireOptions" :key="String(opt.value)" :label="opt.label" :value="opt.value" />
            </el-select>
          </el-form-item>
        </el-col>
      </el-row>

      <el-row :gutter="16">
        <el-col :xs="24" :sm="12">
          <el-form-item label="生效时间">
            <el-date-picker
              v-model="form.start_at"
              type="datetime"
              value-format="YYYY-MM-DD HH:mm:ss"
              placeholder="立即生效"
              clearable
              class="u-w-full"
            />
          </el-form-item>
        </el-col>
        <el-col :xs="24" :sm="12">
          <el-form-item label="最大访问次数" prop="max_visits">
            <el-input
              v-model="form.max_visits"
              placeholder="留空不限；填 1 即一次性链接"
              clearable
              inputmode="numeric"
            />
          </el-form-item>
        </el-col>
      </el-row>

      <el-row :gutter="16">
        <el-col :xs="24" :sm="12">
          <el-form-item prop="title">
            <template #label>
              标题
              <span class="hint mono">可选</span>
            </template>
            <el-input v-model="form.title" placeholder="便于识别的备注名" clearable />
          </el-form-item>
        </el-col>
        <el-col :xs="24" :sm="12">
          <el-form-item label="分组">
            <el-select v-model="form.category_id" placeholder="选择分组" clearable class="u-w-full">
              <el-option v-for="c in URL_CATEGORIES" :key="c.id" :label="c.name" :value="c.id" />
            </el-select>
          </el-form-item>
        </el-col>
      </el-row>

      <el-form-item :label="t('标签')">
        <TagSelect
          v-model="form.tag_ids"
          :placeholder="t('选择标签，可直接输入新标签名创建')"
          :aria-label="t('标签')"
          data-testid="short-url-tags"
        />
      </el-form-item>

      <el-form-item label="内部备注">
        <el-input
          v-model="form.notes"
          type="textarea"
          :rows="2"
          maxlength="500"
          show-word-limit
          placeholder="仅管理台可见的协作备注，例如投放负责人、合作方或使用场景（访客不可见）"
          data-testid="short-url-notes"
        />
      </el-form-item>

      <el-form-item label="短链域名">
        <el-select
          v-model="form.domain_id"
          placeholder="默认域名"
          clearable
          class="u-w-full"
          :disabled="!activeDomains.length"
        >
          <el-option v-for="d in activeDomains" :key="d.id" :label="`${d.scheme}://${d.domain}`" :value="d.id" />
        </el-select>
      </el-form-item>

      <el-form-item label="访问密码">
        <div v-if="isEdit" class="pw-mode">
          <el-radio-group v-model="passwordMode" class="pw-mode__radios">
            <el-radio value="keep">{{ editing?.has_password ? '保留现有密码' : '不设置' }}</el-radio>
            <el-radio value="set">设置新密码</el-radio>
            <el-radio v-if="editing?.has_password" value="clear">清除密码</el-radio>
          </el-radio-group>
          <el-input
            v-if="passwordMode === 'set'"
            v-model="form.password"
            type="password"
            show-password
            placeholder="可选，访问此链接需输入密码"
            :maxlength="72"
            clearable
            class="pw-mode__input"
          />
        </div>
        <el-input
          v-else
          v-model="form.password"
          type="password"
          show-password
          placeholder="可选，访问此链接需输入密码"
          :maxlength="72"
          clearable
        />
      </el-form-item>

      <el-form-item label="查询参数透传">
        <div class="growth-switch">
          <el-switch v-model="form.forward_query" data-testid="forward-query-switch" />
          <span class="growth-hint"
            >开启后，访客访问短链时携带的 ? 参数会合并到跳转目标（目标已有同名参数时保留目标值）</span
          >
        </div>
      </el-form-item>

      <el-form-item label="额外路径转发">
        <div class="growth-switch">
          <el-switch v-model="form.forward_path" data-testid="forward-path-switch" />
          <span class="growth-hint"
            >开启后，短码后面的额外路径会追加到跳转目标：例如短码 promo 访问 /promo/2026/report 会跳转到
            目标地址/2026/report（多段短码本身优先精确匹配）</span
          >
        </div>
      </el-form-item>

      <el-form-item label="转化追踪">
        <div class="growth-switch">
          <el-switch v-model="form.conv_track" data-testid="conv-track-switch" />
          <span class="growth-hint"
            >开启后跳转目标会附带 dwz_cid 点击标识；落地页引入 &lt;script src="/conv.js"&gt; 并调用 dwzTrack('事件名', {
            value }) 即可把转化归因到本短链</span
          >
        </div>
      </el-form-item>

      <el-form-item label="链接预览（Open Graph，可选）">
        <div class="og-grid">
          <el-input
            v-model="form.og_title"
            placeholder="预览标题，如：春季新品发布会（≤120 字）"
            maxlength="120"
            clearable
            data-testid="og-title"
          />
          <el-input
            v-model="form.og_description"
            placeholder="预览描述（≤255 字）"
            maxlength="255"
            clearable
            data-testid="og-description"
          />
          <div class="og-image-row">
            <el-input
              v-model="form.og_image"
              placeholder="预览图片地址 https://…（≤2048 字符）或点击右侧上传"
              maxlength="2048"
              clearable
              data-testid="og-image"
            />
            <el-button size="small" :loading="ogUploading" data-testid="og-upload" @click="triggerOgUpload"
              >上传图片</el-button
            >
            <input
              ref="ogFileInput"
              type="file"
              accept="image/png,image/jpeg,image/webp,image/gif"
              class="og-file-input"
              data-testid="og-file-input"
              @change="onOgFileChange"
            />
          </div>
          <span class="growth-hint"
            >配置后，聊天软件 / 搜索引擎的链接预览爬虫会抓取这些 Open Graph 信息；普通访客仍直接 302 跳转；可直接上传
            ≤512 KB 的 PNG / JPEG / WebP / GIF 图片</span
          >
        </div>
      </el-form-item>

      <el-form-item label="跳转中间页与像素">
        <div class="interstitial-box">
          <div class="growth-switch">
            <el-switch v-model="form.interstitial_enabled" data-testid="interstitial-switch" />
            <span class="growth-hint"
              >开启后，真人访客先看到带倒计时的中间页（meta 刷新，无脚本执行）再跳转目标；机器人与链接预览仍直接
              302。中间页可同时触发图片像素信标，用于投放归因。</span
            >
          </div>
          <template v-if="form.interstitial_enabled">
            <div class="inter-grid">
              <el-input
                v-model="form.interstitial_title"
                maxlength="120"
                placeholder="标题（可选，默认使用短链标题）"
                data-testid="interstitial-title"
              />
              <el-input
                v-model="form.interstitial_message"
                maxlength="255"
                placeholder="提示语（可选）"
                data-testid="interstitial-message"
              />
              <div class="inter-delay">
                <span>倒计时</span>
                <el-input-number
                  v-model="form.interstitial_delay"
                  :min="1"
                  :max="30"
                  size="small"
                  data-testid="interstitial-delay"
                />
                <span>秒</span>
              </div>
            </div>
            <div class="pixel-head">
              <span class="growth-hint">图片像素信标（最多 10 个，仅支持图片类；中间页禁止第三方脚本）</span>
              <el-button link type="primary" size="small" data-testid="pixel-add" @click="addPixel"
                >+ 添加像素</el-button
              >
            </div>
            <div v-if="!form.pixels.length" class="pixel-empty">未配置像素（可选）</div>
            <div v-for="(px, pi) in form.pixels" :key="pi" class="pixel-row">
              <el-select v-model="px.type" class="pixel-type">
                <el-option label="Meta Pixel" value="meta" />
                <el-option label="Google Analytics" value="google" />
                <el-option label="百度统计" value="baidu" />
                <el-option label="自定义图片地址" value="custom" />
              </el-select>
              <el-input
                v-if="px.type === 'custom'"
                v-model="px.url"
                placeholder="https://…/pixel.gif"
                class="pixel-val"
              />
              <el-input
                v-else
                v-model="px.id"
                :placeholder="px.type === 'meta' ? 'Pixel ID' : px.type === 'google' ? 'G-XXXXXXX' : '站点 ID'"
                class="pixel-val"
              />
              <el-button link type="danger" @click="form.pixels.splice(pi, 1)">删除</el-button>
            </div>
          </template>
        </div>
      </el-form-item>

      <el-form-item v-if="isEdit" label="状态">
        <el-radio-group v-model="form.status">
          <el-radio :value="1">启用</el-radio>
          <el-radio :value="0">禁用</el-radio>
        </el-radio-group>
      </el-form-item>
    </el-form>

    <template #footer>
      <el-button @click="visible = false">取消</el-button>
      <el-button type="primary" :loading="submitting" @click="handleSubmit">
        {{ isEdit ? '保存修改' : '创建短链' }}
      </el-button>
    </template>
  </el-dialog>
</template>

<style scoped>
.hint {
  margin-left: 6px;
  font-size: 10px;
  letter-spacing: 0.1em;
  color: var(--dwz-text-dim);
  font-weight: 400;
}

:deep(.el-form-item__label) {
  font-weight: 700;
  color: var(--dwz-ink);
  padding-bottom: 4px;
}

.pw-mode {
  display: flex;
  flex-direction: column;
  gap: 8px;
  width: 100%;
}

.pw-mode__radios {
  width: 100%;
}

.pw-mode__input {
  width: 100%;
}

.utm-bar {
  margin-top: 4px;
}

.utm-builder {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  margin-top: 6px;
  padding: 10px;
  border: 1px dashed var(--dwz-line);
  border-radius: 8px;
  background: var(--el-fill-color-lighter);
  width: 100%;
}

.utm-builder > :last-child {
  grid-column: 1 / -1;
  justify-self: start;
}

.growth-switch {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  width: 100%;
}

.growth-hint {
  font-size: 12px;
  line-height: 1.6;
  color: var(--el-text-color-secondary);
}

.og-grid {
  display: flex;
  flex-direction: column;
  gap: 8px;
  width: 100%;
}

@media (max-width: 640px) {
  .utm-builder {
    grid-template-columns: 1fr;
  }
}

.utm-presets {
  grid-column: 1 / -1;
  display: flex;
  gap: 8px;
  align-items: center;
}

.utm-presets :deep(.el-select) {
  flex: 1;
}

.og-image-row {
  display: flex;
  gap: 8px;
  align-items: center;
  width: 100%;
}

.og-file-input {
  display: none;
}

/* ---------------- 场景模板（v1.30） ---------------- */
.tpl-panel {
  margin: 0 0 14px;
  padding: 12px 12px 10px;
  border: 1px solid var(--dwz-line);
  border-radius: 10px;
  background: var(--dwz-surface-2);
}

.tpl-panel__head {
  display: flex;
  align-items: baseline;
  gap: 8px;
  margin-bottom: 8px;
}

.tpl-panel__label {
  font-size: 13px;
  font-weight: 700;
  color: var(--dwz-text);
}

.tpl-panel__hint {
  font-size: 11.5px;
  color: var(--dwz-text-dim);
}

.tpl-panel__chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.tpl-chip {
  appearance: none;
  border: 1px solid var(--dwz-line);
  background: var(--dwz-surface);
  color: var(--dwz-text);
  border-radius: 999px;
  padding: 4px 12px;
  font-size: 12.5px;
  line-height: 1.5;
  cursor: pointer;
  transition: all 0.15s ease;
}

.tpl-chip:hover {
  border-color: var(--dwz-petrol);
  color: var(--dwz-petrol);
}

.tpl-chip--active {
  border-color: var(--dwz-petrol);
  background: var(--dwz-brand-soft);
  color: var(--dwz-petrol-strong);
  font-weight: 600;
}

.tpl-panel__desc {
  margin: 8px 0 0;
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--dwz-text-dim);
}

/* 跳转中间页与像素（v1.31） */
.interstitial-box {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px;
  border: 1px solid var(--dwz-line);
  border-radius: 10px;
  background: var(--dwz-surface-2);
}
.inter-grid {
  display: grid;
  grid-template-columns: 1fr 1fr auto;
  gap: 8px;
  align-items: center;
}
.inter-delay {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--dwz-text-dim);
}
.pixel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
.pixel-empty {
  font-size: 12px;
  color: var(--dwz-text-dim);
}
.pixel-row {
  display: flex;
  align-items: center;
  gap: 8px;
}
.pixel-type {
  width: 170px;
  flex: none;
}
.pixel-val {
  flex: 1 1 auto;
}
@media (max-width: 720px) {
  .inter-grid {
    grid-template-columns: 1fr;
  }
  .pixel-row {
    flex-wrap: wrap;
  }
  .pixel-type {
    width: 100%;
  }
}
</style>
