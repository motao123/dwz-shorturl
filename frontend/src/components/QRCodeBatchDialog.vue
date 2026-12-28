<script setup lang="ts">
/**
 * 批量二维码导出对话框（管理台与会员中心共用）。
 *
 * 只负责样式收集 / 校验 / 本地预览，实际渲染与打包由后端完成：
 *   - 管理中心 POST /admin/api/short-urls/qrcodes
 *   - 会员中心 POST /member/api/links/qrcodes
 * 预览用前端 qrcode 包即时渲染，服务端导出与预览使用同一组参数（尺寸、边距、
 * 颜色、纠错级别、中心 Logo），避免「预览一套、下载一套」。
 */
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import dayjs from 'dayjs'
import { validateQRBatchCount, validateQRCodeStyle } from '@/utils/qrCode'

export interface QRBatchPayload {
  size: number
  margin: number
  foreground: string
  background: string
  level: 'L' | 'M' | 'Q' | 'H'
  logo?: string
  /** v1.31 二维码 2.0：格式 / 模板 / 模块样式 / 模板文案 */
  format?: 'png' | 'svg' | 'pdf'
  template?: 'plain' | 'card' | 'poster'
  shape?: 'square' | 'rounded' | 'dots'
  title?: string
  caption?: string
}

const props = withDefaults(
  defineProps<{
    modelValue: boolean
    /** 待导出的短链 id 列表 */
    ids: number[]
    /** 第一条短链的短链地址，用于本地预览 */
    previewUrl?: string
    /** 执行导出的请求（由调用方注入各自的接口） */
    exporter: (payload: QRBatchPayload) => Promise<Blob>
    /** 单次导出上限，仅用于展示，实际以后端为准 */
    maxCount?: number
  }>(),
  { previewUrl: '', maxCount: 50 }
)

const emit = defineEmits<{ 'update:modelValue': [boolean] }>()

const SIZE_OPTIONS = [
  { label: '256px', value: 256 },
  { label: '320px', value: 320 },
  { label: '512px', value: 512 },
  { label: '1024px', value: 1024 }
]
const LEVEL_OPTIONS = [
  { label: 'L（约 7%）', value: 'L' as const },
  { label: 'M（约 15%）', value: 'M' as const },
  { label: 'Q（约 25%）', value: 'Q' as const },
  { label: 'H（约 30%，推荐含 Logo）', value: 'H' as const }
]

/** Logo 限制与后端一致：PNG/JPEG/GIF，≤256KB */
const MAX_LOGO_BYTES = 256 * 1024
const ALLOWED_LOGO_TYPES = ['image/png', 'image/jpeg', 'image/gif']

const FORMAT_OPTIONS = [
  { label: 'PNG 位图', value: 'png' as const },
  { label: 'SVG 矢量', value: 'svg' as const },
  { label: 'PDF 打印', value: 'pdf' as const }
]
const TEMPLATE_OPTIONS = [
  { label: '纯二维码', value: 'plain' as const },
  { label: '卡片', value: 'card' as const },
  { label: '海报', value: 'poster' as const }
]
const SHAPE_OPTIONS = [
  { label: '方形', value: 'square' as const },
  { label: '圆角', value: 'rounded' as const },
  { label: '圆点', value: 'dots' as const }
]

const format = ref<'png' | 'svg' | 'pdf'>('png')
const template = ref<'plain' | 'card' | 'poster'>('plain')
const shape = ref<'square' | 'rounded' | 'dots'>('square')
const title = ref('')
const caption = ref('')
const size = ref(320)
const margin = ref(2)
const foreground = ref('#000000')
const background = ref('#ffffff')
const level = ref<'L' | 'M' | 'Q' | 'H'>('M')
const logoDataUrl = ref('')
const logoName = ref('')
const exporting = ref(false)

const previewBox = ref<HTMLElement | null>(null)
const previewError = ref('')

/** 前台校验与后端一致：颜色不能相同 */
const colorConflict = computed(() => foreground.value.toLowerCase() === background.value.toLowerCase())
const overLimit = computed(() => props.ids.length > props.maxCount)

/**
 * Logo 改用了高纠错级别以外的情况提醒一次：中心 Logo 会覆盖模块，M 级别下更容易扫不出。
 */
const logoLevelHint = computed(() => Boolean(logoDataUrl.value) && level.value !== 'H')

function buildPayload(): QRBatchPayload {
  const payload: QRBatchPayload = {
    size: size.value,
    margin: margin.value,
    foreground: foreground.value,
    background: background.value,
    level: level.value,
    format: format.value,
    template: template.value,
    shape: shape.value
  }
  if (format.value === 'svg' && (template.value === 'card' || template.value === 'poster')) {
    if (title.value.trim()) payload.title = title.value.trim()
    if (caption.value.trim()) payload.caption = caption.value.trim()
  }
  if (logoDataUrl.value) payload.logo = logoDataUrl.value
  return payload
}

// 用前端 qrcode 包渲染预览；与服务端同样的参数组合
async function renderPreview() {
  const el = previewBox.value
  if (!el) return
  if (!props.previewUrl) {
    el.innerHTML = ''
    previewError.value = '没有可用于预览的短链地址'
    return
  }
  if (colorConflict.value) {
    previewError.value = '前景色与背景色不能相同'
    return
  }
  previewError.value = ''
  try {
    const QRCode = (await import('qrcode')).default
    const canvas = document.createElement('canvas')
    el.innerHTML = ''
    el.appendChild(canvas)
    await QRCode.toCanvas(canvas, props.previewUrl, {
      width: Math.min(size.value, 320),
      margin: margin.value,
      errorCorrectionLevel: level.value,
      color: { dark: foreground.value, light: background.value }
    })
    if (logoDataUrl.value) {
      // Logo 以绝对定位水印的方式叠在预览上，仅作观感示意
      const img = document.createElement('img')
      img.src = logoDataUrl.value
      img.alt = ''
      img.className = 'qr-preview__logo'
      el.appendChild(img)
    }
  } catch {
    previewError.value = '预览生成失败，参数可能不被支持'
  }
}

watch(
  () => [
    props.modelValue,
    props.previewUrl,
    size.value,
    margin.value,
    foreground.value,
    background.value,
    level.value,
    logoDataUrl.value
  ],
  () => {
    if (props.modelValue) void renderPreview()
  },
  { immediate: true }
)

function onLogoSelected(file: File | null | undefined) {
  if (!file) return
  if (!ALLOWED_LOGO_TYPES.includes(file.type)) {
    ElMessage.error('Logo 仅支持 PNG / JPEG / GIF 图片')
    return
  }
  if (file.size > MAX_LOGO_BYTES) {
    ElMessage.error(`Logo 不能超过 ${MAX_LOGO_BYTES / 1024}KB`)
    return
  }
  const reader = new FileReader()
  reader.onload = () => {
    const result = String(reader.result || '')
    if (!result.startsWith('data:image/')) {
      ElMessage.error('Logo 读取失败')
      return
    }
    logoDataUrl.value = result
    logoName.value = file.name
  }
  reader.onerror = () => ElMessage.error('Logo 读取失败')
  reader.readAsDataURL(file)
}

function clearLogo() {
  logoDataUrl.value = ''
  logoName.value = ''
}

/** 阻止 el-upload 的自动上传：这里只取本地文件，绝不把图片发到外部 */
function onUploadChange(uploadFile: { raw?: File }) {
  onLogoSelected(uploadFile.raw)
}

async function submit() {
  const countError = validateQRBatchCount(props.ids.length, props.maxCount)
  if (countError) {
    ElMessage.warning(countError)
    return
  }
  // 与后端同一组约束：越界参数在前端就被拦住，省一次必然失败的请求
  const styleErrors = validateQRCodeStyle(buildPayload())
  if (styleErrors.length) {
    ElMessage.error(styleErrors[0])
    return
  }
  exporting.value = true
  try {
    const blob = await props.exporter(buildPayload())
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `qrcodes-${dayjs().format('YYYYMMDD-HHmmss')}.zip`
    document.body.appendChild(a)
    a.click()
    a.remove()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
    ElMessage.success(`已导出 ${props.ids.length} 个二维码`)
    emit('update:modelValue', false)
  } catch (err) {
    ElMessage.error(err instanceof Error && err.message ? err.message : '二维码导出失败')
  } finally {
    exporting.value = false
  }
}

function close() {
  emit('update:modelValue', false)
}
</script>

<template>
  <el-dialog
    :model-value="modelValue"
    title="批量导出二维码"
    width="560px"
    align-center
    @update:model-value="emit('update:modelValue', $event)"
  >
    <div class="qr-batch">
      <div class="qr-batch__preview">
        <div ref="previewBox" class="qr-preview" />
        <p v-if="previewError" class="qr-batch__err">{{ previewError }}</p>
        <p v-else class="qr-batch__hint mono">{{ previewUrl || '—' }}</p>
        <p class="qr-batch__count">
          将导出 <b>{{ ids.length }}</b> 条短链（单次上限 {{ maxCount }} 条）
        </p>
      </div>

      <div class="qr-batch__form">
        <div class="qr-row">
          <label>导出格式</label>
          <el-radio-group v-model="format" size="small" data-testid="qr-format">
            <el-radio-button v-for="o in FORMAT_OPTIONS" :key="o.value" :value="o.value">
              {{ o.label }}
            </el-radio-button>
          </el-radio-group>
        </div>
        <template v-if="format === 'svg'">
          <div class="qr-row">
            <label>模块样式</label>
            <el-radio-group v-model="shape" size="small" data-testid="qr-shape">
              <el-radio-button v-for="o in SHAPE_OPTIONS" :key="o.value" :value="o.value">
                {{ o.label }}
              </el-radio-button>
            </el-radio-group>
          </div>
          <div class="qr-row">
            <label>模板</label>
            <el-radio-group v-model="template" size="small" data-testid="qr-template">
              <el-radio-button v-for="o in TEMPLATE_OPTIONS" :key="o.value" :value="o.value">
                {{ o.label }}
              </el-radio-button>
            </el-radio-group>
          </div>
          <template v-if="template === 'card' || template === 'poster'">
            <div class="qr-row">
              <label>标题</label>
              <el-input v-model="title" size="small" maxlength="60" placeholder="如：扫码访问活动页（可选）" />
            </div>
            <div class="qr-row">
              <label>说明文字</label>
              <el-input v-model="caption" size="small" maxlength="120" placeholder="卡片/海报底部说明（可选）" />
            </div>
          </template>
        </template>
        <div class="qr-row">
          <label>尺寸</label>
          <el-radio-group v-model="size" size="small">
            <el-radio-button v-for="o in SIZE_OPTIONS" :key="o.value" :value="o.value">
              {{ o.label }}
            </el-radio-button>
          </el-radio-group>
        </div>
        <div class="qr-row">
          <label>边距（模块）</label>
          <el-input-number v-model="margin" :min="0" :max="10" size="small" controls-position="right" />
        </div>
        <div class="qr-row">
          <label>纠错级别</label>
          <el-select v-model="level" size="small" class="u-w-200">
            <el-option v-for="o in LEVEL_OPTIONS" :key="o.value" :label="o.label" :value="o.value" />
          </el-select>
        </div>
        <div class="qr-row">
          <label>前景色</label>
          <el-color-picker v-model="foreground" size="small" />
          <label class="qr-row__gap">背景色</label>
          <el-color-picker v-model="background" size="small" />
        </div>
        <div class="qr-row">
          <label>中心 Logo（可选）</label>
          <el-upload
            :auto-upload="false"
            :show-file-list="false"
            :on-change="onUploadChange"
            accept="image/png,image/jpeg,image/gif"
          >
            <el-button size="small">选择图片</el-button>
          </el-upload>
          <span v-if="logoName" class="qr-batch__logo">{{ logoName }}</span>
          <el-button v-if="logoName" size="small" text @click="clearLogo">移除</el-button>
        </div>
        <p v-if="logoLevelHint" class="qr-batch__warn">
          Logo 会遮挡部分模块，建议将纠错级别设为 H，导出后请先扫码验证。
        </p>
        <p v-if="colorConflict" class="qr-batch__err">前景色与背景色不能相同</p>
        <p class="qr-batch__note">
          Logo 仅在本机读取，不会上传到第三方；服务端不接受远程 Logo 地址。SVG 支持矢量模板（卡片/海报），PDF
          为单页打印版二维码图像；左侧预览仅示意二维码本身。
        </p>
      </div>
    </div>
    <template #footer>
      <el-button @click="close">取消</el-button>
      <el-button type="primary" :loading="exporting" :disabled="!ids.length || overLimit" @click="submit">
        导出 ZIP
      </el-button>
    </template>
  </el-dialog>
</template>

<style scoped>
.qr-batch {
  display: grid;
  grid-template-columns: 200px 1fr;
  gap: 18px;
}
.qr-batch__preview {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
}
.qr-preview {
  position: relative;
  width: 180px;
  height: 180px;
  display: flex;
  align-items: center;
  justify-content: center;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
  overflow: hidden;
  background: #fff;
}
.qr-preview :deep(canvas) {
  width: 100% !important;
  height: 100% !important;
}
.qr-preview__logo {
  position: absolute;
  width: 26%;
  height: 26%;
  object-fit: contain;
  background: #fff;
  border-radius: 4px;
  padding: 2px;
}
.qr-batch__hint {
  font-size: 11px;
  word-break: break-all;
  color: var(--el-text-color-secondary);
  margin: 0;
  text-align: center;
}
.qr-batch__count {
  margin: 0;
  font-size: 12px;
  color: var(--el-text-color-regular);
}
.qr-batch__form {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.qr-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.qr-row > label {
  font-size: 12px;
  color: var(--el-text-color-regular);
  min-width: 84px;
}
.qr-row__gap {
  margin-left: 8px;
}
.qr-batch__logo {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  max-width: 120px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.qr-batch__warn,
.qr-batch__err {
  font-size: 12px;
  margin: 0;
  color: var(--el-color-warning);
}
.qr-batch__err {
  color: var(--el-color-danger);
}
.qr-batch__note {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  margin: 0;
}
@media (max-width: 640px) {
  .qr-batch {
    grid-template-columns: 1fr;
  }
}
</style>
