<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import dayjs from 'dayjs'
import { Plus, Refresh, Delete, Upload, Top, Bottom, Link as LinkIcon } from '@element-plus/icons-vue'
import { copyText } from '@/utils/clipboard'
import type { BioPage, BioLink, BioPagePayload, BioSocial, BioSocialPlatform, BioButtonStyle, BioLead } from '@/api/bio'

// Shared link-in-bio manager (v1.26): admin workspace pages and member-center
// pages use the same UI with their own API functions injected by the parent,
// so ownership scoping stays entirely in the backend handlers.
const props = withDefaults(
  defineProps<{
    loadPages: () => Promise<BioPage[]>
    get: (id: number) => Promise<BioPage>
    create: (data: BioPagePayload) => Promise<BioPage>
    update: (id: number, data: BioPagePayload) => Promise<BioPage>
    remove: (id: number) => Promise<{ deleted: boolean }>
    uploadAvatar: (dataUrl: string) => Promise<{ url: string }>
    translate?: (text: string, vars?: Record<string, string | number>) => string
    heading?: string
    subheading?: string
    headingHidden?: boolean
    /** v1.32 留资线索：未注入时隐藏「留资」入口（例如旧测试/嵌入场景） */
    listLeads?: (
      id: number,
      page: number,
      perPage: number
    ) => Promise<{ list: BioLead[]; total: number; page: number; per_page: number }>
    deleteLead?: (id: number, leadId: number) => Promise<{ deleted: boolean }>
    exportLeads?: (id: number, slug?: string) => Promise<void>
    /** 顶栏「新建」带 ?new=1 进入时自动打开创建弹窗（仅触发一次） */
    autoCreate?: boolean
  }>(),
  {
    translate: undefined,
    heading: '个人主页',
    subheading: '把多个链接聚合到 /bio/:slug 公网主页，适合社媒简介与个人名片；每个链接的点击都会单独计数。',
    headingHidden: false,
    listLeads: undefined,
    deleteLead: undefined,
    exportLeads: undefined,
    autoCreate: false
  }
)

function tr(text: string, vars?: Record<string, string | number>): string {
  return props.translate ? props.translate(text, vars) : text
}

const loading = ref(false)
const rows = ref<BioPage[]>([])

async function load() {
  loading.value = true
  try {
    const res = await props.loadPages()
    rows.value = Array.isArray(res) ? res : []
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : tr('加载个人主页失败'))
  } finally {
    loading.value = false
  }
}

function publicUrl(slug: string): string {
  return `${window.location.origin}/bio/${slug}`
}

async function copyLink(raw: unknown) {
  const row = raw as BioPage
  try {
    await copyText(publicUrl(row.slug))
    ElMessage.success(tr('已复制个人主页地址'))
  } catch {
    ElMessage.error(tr('复制失败，请手动复制'))
  }
}

/* ---------------- 新建 / 编辑 ---------------- */
const dialogVisible = ref(false)
const editingId = ref<number | null>(null)
const saving = ref(false)
const uploadingAvatar = ref(false)
const avatarInput = ref<HTMLInputElement | null>(null)

const ACCENT_OPTIONS: { value: string; label: string; hex: string }[] = [
  { value: '', label: '默认（品牌蓝）', hex: '#155eef' },
  { value: '#155eef', label: '品牌蓝', hex: '#155eef' },
  { value: '#6d28d9', label: '紫罗兰', hex: '#6d28d9' },
  { value: '#db2777', label: '玫红', hex: '#db2777' },
  { value: '#d97706', label: '琥珀', hex: '#d97706' },
  { value: '#059669', label: '翠绿', hex: '#059669' },
  { value: '#0d9488', label: '青碧', hex: '#0d9488' },
  { value: '#0f172a', label: '墨黑', hex: '#475569' },
  { value: '#dc2626', label: '朱红', hex: '#dc2626' }
]

const SOCIAL_PLATFORMS: { value: BioSocialPlatform; label: string; hint: string; kind: 'link' | 'email' | 'text' }[] = [
  { value: 'website', label: '网站', hint: 'https://…', kind: 'link' },
  { value: 'github', label: 'GitHub', hint: 'https://github.com/…', kind: 'link' },
  { value: 'x', label: 'X', hint: 'https://x.com/…', kind: 'link' },
  { value: 'weibo', label: '微博', hint: 'https://weibo.com/…', kind: 'link' },
  { value: 'bilibili', label: '哔哩哔哩', hint: 'https://space.bilibili.com/…', kind: 'link' },
  { value: 'zhihu', label: '知乎', hint: 'https://www.zhihu.com/…', kind: 'link' },
  { value: 'douyin', label: '抖音', hint: 'https://www.douyin.com/…', kind: 'link' },
  { value: 'xiaohongshu', label: '小红书', hint: 'https://www.xiaohongshu.com/…', kind: 'link' },
  { value: 'wechat', label: '微信', hint: '填写微信号', kind: 'text' },
  { value: 'email', label: '邮箱', hint: 'name@example.com', kind: 'email' },
  { value: 'telegram', label: 'Telegram', hint: 'https://t.me/…', kind: 'link' },
  { value: 'youtube', label: 'YouTube', hint: 'https://youtube.com/…', kind: 'link' },
  { value: 'linkedin', label: 'LinkedIn', hint: 'https://linkedin.com/in/…', kind: 'link' },
  { value: 'rss', label: 'RSS', hint: 'https://example.com/feed.xml', kind: 'link' }
]

function socialDef(platform: string) {
  return SOCIAL_PLATFORMS.find((p) => p.value === platform) || SOCIAL_PLATFORMS[0]
}

const form = reactive<{
  slug: string
  title: string
  bio: string
  avatar_url: string
  theme: 'light' | 'dark' | 'auto'
  published: boolean
  links: BioLink[]
  accent_color: string
  button_style: BioButtonStyle
  company: string
  role: string
  location: string
  contact_email: string
  contact_phone: string
  socials: BioSocial[]
  lead_form_enabled: boolean
  lead_form_title: string
  lead_form_note: string
}>({
  slug: '',
  title: '',
  bio: '',
  avatar_url: '',
  theme: 'light',
  published: true,
  links: [],
  accent_color: '',
  button_style: 'rounded',
  company: '',
  role: '',
  location: '',
  contact_email: '',
  contact_phone: '',
  socials: [],
  lead_form_enabled: false,
  lead_form_title: '',
  lead_form_note: ''
})

function emptyLink(): BioLink {
  return { title: '', url: '', description: '' }
}

function addSocial() {
  if (form.socials.length >= 10) {
    ElMessage.warning(tr('社交图标最多 10 个'))
    return
  }
  const used = new Set(form.socials.map((s) => s.platform))
  const next = SOCIAL_PLATFORMS.find((p) => !used.has(p.value)) || SOCIAL_PLATFORMS[0]
  form.socials.push({ platform: next.value, url: '' })
}

function removeSocial(index: number) {
  form.socials.splice(index, 1)
}

function resetForm() {
  form.slug = ''
  form.title = ''
  form.bio = ''
  form.avatar_url = ''
  form.theme = 'light'
  form.published = true
  form.links = [emptyLink()]
  form.accent_color = ''
  form.button_style = 'rounded'
  form.company = ''
  form.role = ''
  form.location = ''
  form.contact_email = ''
  form.contact_phone = ''
  form.socials = []
  form.lead_form_enabled = false
  form.lead_form_title = ''
  form.lead_form_note = ''
}

function openCreate() {
  editingId.value = null
  resetForm()
  dialogVisible.value = true
}

watch(
  () => props.autoCreate,
  (open) => {
    if (open) openCreate()
  },
  { immediate: true }
)

async function openEdit(raw: unknown) {
  const row = raw as BioPage
  editingId.value = row.id
  try {
    const full = await props.get(row.id)
    form.slug = full.slug
    form.title = full.title
    form.bio = full.bio || ''
    form.avatar_url = full.avatar_url || ''
    form.theme = full.theme || 'light'
    form.published = full.published !== false
    form.links = (full.links || []).map((l) => ({
      id: l.id,
      title: l.title,
      url: l.url,
      description: l.description || ''
    }))
    if (!form.links.length) form.links = [emptyLink()]
    form.accent_color = full.accent_color || ''
    form.button_style = full.button_style || 'rounded'
    form.company = full.company || ''
    form.role = full.role || ''
    form.location = full.location || ''
    form.contact_email = full.contact_email || ''
    form.contact_phone = full.contact_phone || ''
    form.socials = (full.socials || []).map((s) => ({ platform: s.platform, url: s.url }))
    form.lead_form_enabled = Boolean(full.lead_form_enabled)
    form.lead_form_title = full.lead_form_title || ''
    form.lead_form_note = full.lead_form_note || ''
    dialogVisible.value = true
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : tr('加载个人主页失败'))
  }
}

function addLink() {
  if (form.links.length >= 50) {
    ElMessage.warning(tr('最多添加 50 个链接'))
    return
  }
  form.links.push(emptyLink())
}

function removeLink(index: number) {
  form.links.splice(index, 1)
}

function moveLink(index: number, delta: number) {
  const next = index + delta
  if (next < 0 || next >= form.links.length) return
  const tmp = form.links[index]
  form.links[index] = form.links[next]
  form.links[next] = tmp
}

function triggerAvatarUpload() {
  avatarInput.value?.click()
}

async function onAvatarFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  if (!['image/png', 'image/jpeg', 'image/webp', 'image/gif'].includes(file.type)) {
    ElMessage.warning(tr('仅支持 PNG / JPEG / WebP / GIF 图片'))
    return
  }
  if (file.size > 512 * 1024) {
    ElMessage.warning(tr('图片不能超过 512 KB'))
    return
  }
  uploadingAvatar.value = true
  try {
    const dataUrl = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader()
      reader.onload = () => resolve(String(reader.result || ''))
      reader.onerror = () => reject(new Error(tr('读取图片失败')))
      reader.readAsDataURL(file)
    })
    const res = await props.uploadAvatar(dataUrl)
    form.avatar_url = res.url
    ElMessage.success(tr('头像已上传'))
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : tr('上传头像失败'))
  } finally {
    uploadingAvatar.value = false
  }
}

async function submit() {
  const slug = form.slug.trim().toLowerCase()
  if (!slug) {
    ElMessage.warning(tr('请填写主页短路径（slug）'))
    return
  }
  if (!/^[a-z0-9][a-z0-9-]{0,46}[a-z0-9]$/.test(slug)) {
    ElMessage.warning(tr('主页短路径需为 2–48 位小写字母、数字或连字符'))
    return
  }
  if (!form.title.trim()) {
    ElMessage.warning(tr('请填写主页标题'))
    return
  }
  // 链接行允许留空占位（用户新增一行后没填）；提交前过滤完全空白的行，但若只填了一半要提示。
  const links: BioLink[] = []
  for (let i = 0; i < form.links.length; i++) {
    const l = form.links[i]
    const title = l.title.trim()
    const url = l.url.trim()
    if (!title && !url && !l.description.trim()) continue
    if (!title || !url) {
      ElMessage.warning(tr('第 {n} 个链接需要同时填写标题与目标地址', { n: i + 1 }))
      return
    }
    links.push({ id: l.id, title, url, description: l.description.trim() })
  }
  const socials: BioSocial[] = []
  for (let i = 0; i < form.socials.length; i++) {
    const s = form.socials[i]
    const url = (s.url || '').trim()
    if (!url) {
      ElMessage.warning(tr('第 {n} 个社交图标需要填写地址或账号', { n: i + 1 }))
      return
    }
    socials.push({ platform: s.platform, url })
  }
  saving.value = true
  try {
    const payload = {
      slug,
      title: form.title.trim(),
      bio: form.bio.trim(),
      avatar_url: form.avatar_url.trim(),
      theme: form.theme,
      published: form.published,
      links,
      accent_color: form.accent_color,
      button_style: form.button_style,
      company: form.company.trim(),
      role: form.role.trim(),
      location: form.location.trim(),
      contact_email: form.contact_email.trim(),
      contact_phone: form.contact_phone.trim(),
      socials,
      lead_form_enabled: form.lead_form_enabled,
      lead_form_title: form.lead_form_title.trim(),
      lead_form_note: form.lead_form_note.trim()
    }
    if (editingId.value) {
      await props.update(editingId.value, payload)
      ElMessage.success(tr('个人主页已更新'))
    } else {
      await props.create(payload)
      ElMessage.success(tr('个人主页已创建'))
    }
    dialogVisible.value = false
    await load()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : tr('保存个人主页失败'))
  } finally {
    saving.value = false
  }
}

async function removePage(raw: unknown) {
  const row = raw as BioPage
  try {
    await ElMessageBox.confirm(
      tr('确定删除个人主页「{title}」吗？公网地址 /bio/{slug} 将立即失效，链接点击数据会一并删除。', {
        title: row.title,
        slug: row.slug
      }),
      tr('删除个人主页'),
      { confirmButtonText: tr('删除'), cancelButtonText: tr('取消'), type: 'warning' }
    )
  } catch {
    return
  }
  try {
    await props.remove(row.id)
    ElMessage.success(tr('个人主页已删除'))
    await load()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : tr('删除个人主页失败'))
  }
}

/* ---------------- v1.32 留资线索 ---------------- */
const leadsVisible = ref(false)
const leadsLoading = ref(false)
const leadsExporting = ref(false)
const leads = ref<BioLead[]>([])
const leadsTotal = ref(0)
const leadsPageNo = ref(1)
const leadPageSize = 20
const leadsPage = ref<BioPage | null>(null)

async function loadLeads(page = 1) {
  if (!props.listLeads || !leadsPage.value) return
  leadsLoading.value = true
  try {
    const res = await props.listLeads(leadsPage.value.id, page, leadPageSize)
    leads.value = Array.isArray(res?.list) ? res.list : []
    leadsTotal.value = Number(res?.total || 0)
    leadsPageNo.value = page
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : tr('加载留资线索失败'))
  } finally {
    leadsLoading.value = false
  }
}

function openLeads(raw: unknown) {
  const row = raw as BioPage
  leadsPage.value = row
  leads.value = []
  leadsTotal.value = 0
  leadsPageNo.value = 1
  leadsVisible.value = true
  void loadLeads(1)
}

async function removeLead(raw: unknown) {
  const row = raw as BioLead
  if (!props.deleteLead || !leadsPage.value) return
  try {
    await ElMessageBox.confirm(
      tr('确定删除「{name}」提交的留资记录吗？', { name: row.name || '—' }),
      tr('删除留资记录'),
      {
        confirmButtonText: tr('删除'),
        cancelButtonText: tr('取消'),
        type: 'warning'
      }
    )
  } catch {
    return
  }
  try {
    await props.deleteLead(leadsPage.value.id, row.id)
    ElMessage.success(tr('留资记录已删除'))
    if (leads.value.length === 1 && leadsPageNo.value > 1) leadsPageNo.value -= 1
    await loadLeads(leadsPageNo.value)
    await load()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : tr('删除留资记录失败'))
  }
}

async function onExportLeads() {
  if (!props.exportLeads || !leadsPage.value) return
  leadsExporting.value = true
  try {
    await props.exportLeads(leadsPage.value.id, leadsPage.value.slug)
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : tr('导出留资记录失败'))
  } finally {
    leadsExporting.value = false
  }
}

const canViewLeads = computed(() => Boolean(props.listLeads))
const canDeleteLead = computed(() => Boolean(props.deleteLead))
const canExportLeads = computed(() => Boolean(props.exportLeads))

const previewSlug = computed(() => form.slug.trim().toLowerCase())
const previewHref = computed(() => (previewSlug.value ? `/bio/${previewSlug.value}` : ''))

onMounted(load)
</script>

<template>
  <div class="bio-admin" data-testid="bio-manager">
    <div class="bio-toolbar" :class="{ 'bio-toolbar--end': headingHidden }">
      <div v-if="!headingHidden">
        <h2 class="bio-heading">{{ tr(heading) }}</h2>
        <p class="bio-desc">{{ tr(subheading) }}</p>
      </div>
      <div class="head-actions">
        <el-button :icon="Refresh" :loading="loading" @click="load">{{ tr('刷新') }}</el-button>
        <el-button type="primary" :icon="Plus" data-testid="bio-create" @click="openCreate">
          {{ tr('新建个人主页') }}
        </el-button>
      </div>
    </div>

    <section class="app-card bio-table-card">
      <el-table v-loading="loading" :data="rows" data-testid="bio-table" :empty-text="tr('暂无个人主页')">
        <el-table-column :label="tr('短路径')" min-width="150">
          <template #default="{ row }">
            <a class="bio-slug-link" :href="`/bio/${row.slug}`" target="_blank" rel="noopener">/bio/{{ row.slug }}</a>
          </template>
        </el-table-column>
        <el-table-column prop="title" :label="tr('标题')" min-width="160" show-overflow-tooltip />
        <el-table-column :label="tr('链接数')" width="84">
          <template #default="{ row }">{{ row.link_count ?? 0 }}</template>
        </el-table-column>
        <el-table-column :label="tr('链接点击')" width="100">
          <template #default="{ row }">{{ row.click_total ?? 0 }}</template>
        </el-table-column>
        <el-table-column prop="views" :label="tr('主页访问')" width="100" />
        <el-table-column :label="tr('留资')" width="80">
          <template #default="{ row }">{{ row.lead_count ?? 0 }}</template>
        </el-table-column>
        <el-table-column :label="tr('状态')" width="88">
          <template #default="{ row }">
            <el-tag size="small" :type="row.published ? 'success' : 'info'" effect="plain" round>
              {{ row.published ? tr('已发布') : tr('未发布') }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="tr('更新时间')" width="168">
          <template #default="{ row }">
            {{ row.updated_at ? dayjs(row.updated_at).format('YYYY-MM-DD HH:mm') : '—' }}
          </template>
        </el-table-column>
        <el-table-column :label="tr('操作')" width="300" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" size="small" :data-testid="`bio-copy-${row.id}`" @click="copyLink(row)">
              {{ tr('复制地址') }}
            </el-button>
            <el-button
              v-if="canViewLeads"
              link
              size="small"
              :data-testid="`bio-leads-${row.id}`"
              @click="openLeads(row)"
            >
              {{ tr('留资') }}
            </el-button>
            <el-button link size="small" :data-testid="`bio-edit-${row.id}`" @click="openEdit(row)">
              {{ tr('编辑') }}
            </el-button>
            <el-button link type="danger" size="small" :data-testid="`bio-delete-${row.id}`" @click="removePage(row)">
              {{ tr('删除') }}
            </el-button>
          </template>
        </el-table-column>
      </el-table>
    </section>

    <el-dialog
      v-model="dialogVisible"
      :title="editingId ? tr('编辑个人主页') : tr('新建个人主页')"
      width="680px"
      :close-on-click-modal="false"
      destroy-on-close
    >
      <el-form label-position="top">
        <div class="bio-form-grid">
          <el-form-item :label="tr('主页短路径（slug）')" required>
            <el-input
              v-model="form.slug"
              maxlength="48"
              :placeholder="tr('例如 about 或 team-links')"
              data-testid="bio-slug"
            >
              <template #prepend>/bio/</template>
            </el-input>
          </el-form-item>
          <el-form-item :label="tr('主页标题')" required>
            <el-input
              v-model="form.title"
              maxlength="100"
              :placeholder="tr('例如 小明 · 内容创作者')"
              data-testid="bio-title"
            />
          </el-form-item>
        </div>
        <el-form-item :label="tr('简介')">
          <el-input
            v-model="form.bio"
            type="textarea"
            :rows="2"
            maxlength="500"
            show-word-limit
            :placeholder="tr('一句话介绍自己或这个主页')"
            data-testid="bio-bio"
          />
        </el-form-item>
        <div class="bio-form-grid">
          <el-form-item :label="tr('主题')">
            <el-select v-model="form.theme" class="u-w-full" data-testid="bio-theme">
              <el-option :label="tr('浅色')" value="light" />
              <el-option :label="tr('深色')" value="dark" />
              <el-option :label="tr('跟随系统')" value="auto" />
            </el-select>
          </el-form-item>
          <el-form-item :label="tr('发布状态')">
            <div class="bio-publish-row">
              <el-switch v-model="form.published" data-testid="bio-published" />
              <span class="bio-hint">{{ form.published ? tr('公网可访问') : tr('仅保存不对外展示') }}</span>
            </div>
          </el-form-item>
        </div>
        <el-form-item :label="tr('头像（可选）')">
          <div class="bio-avatar-row">
            <img v-if="form.avatar_url" class="bio-avatar-preview" :src="form.avatar_url" alt="" />
            <div v-else class="bio-avatar-placeholder" aria-hidden="true">
              <el-icon :size="20"><LinkIcon /></el-icon>
            </div>
            <el-button
              size="small"
              :icon="Upload"
              :loading="uploadingAvatar"
              data-testid="bio-avatar-upload"
              @click="triggerAvatarUpload"
            >
              {{ tr('上传头像') }}
            </el-button>
            <el-button v-if="form.avatar_url" size="small" link type="danger" @click="form.avatar_url = ''">
              {{ tr('移除') }}
            </el-button>
            <input
              ref="avatarInput"
              type="file"
              accept="image/png,image/jpeg,image/webp,image/gif"
              class="bio-file-input"
              data-testid="bio-avatar-file"
              @change="onAvatarFileChange"
            />
            <span class="bio-hint">{{ tr('PNG / JPEG / WebP / GIF，≤512 KB') }}</span>
          </div>
        </el-form-item>

        <div class="bio-section-title">{{ tr('外观与名片') }}</div>
        <div class="bio-form-grid">
          <el-form-item :label="tr('主题配色')">
            <el-select v-model="form.accent_color" class="u-w-full" data-testid="bio-accent">
              <el-option v-for="opt in ACCENT_OPTIONS" :key="opt.value" :label="tr(opt.label)" :value="opt.value">
                <span class="bio-swatch" :style="{ background: opt.hex }"></span>
                <span>{{ tr(opt.label) }}</span>
              </el-option>
            </el-select>
          </el-form-item>
          <el-form-item :label="tr('按钮样式')">
            <el-select v-model="form.button_style" class="u-w-full" data-testid="bio-button-style">
              <el-option :label="tr('圆角')" value="rounded" />
              <el-option :label="tr('胶囊')" value="pill" />
              <el-option :label="tr('直角')" value="square" />
            </el-select>
          </el-form-item>
          <el-form-item :label="tr('公司 / 组织')">
            <el-input v-model="form.company" maxlength="100" data-testid="bio-company" />
          </el-form-item>
          <el-form-item :label="tr('职位 / 头衔')">
            <el-input v-model="form.role" maxlength="100" data-testid="bio-role" />
          </el-form-item>
          <el-form-item :label="tr('所在地')">
            <el-input v-model="form.location" maxlength="100" data-testid="bio-location" />
          </el-form-item>
          <el-form-item :label="tr('联系邮箱')">
            <el-input v-model="form.contact_email" maxlength="120" data-testid="bio-contact-email" />
          </el-form-item>
          <el-form-item :label="tr('联系电话')">
            <el-input v-model="form.contact_phone" maxlength="40" data-testid="bio-contact-phone" />
          </el-form-item>
        </div>

        <div class="bio-links-head">
          <div>
            <strong>{{ tr('社交图标') }}</strong>
            <span class="bio-hint">{{ tr('（最多 10 个，显示在简介下方；微信填微信号，邮箱填邮箱地址）') }}</span>
          </div>
          <el-button size="small" :icon="Plus" data-testid="bio-add-social" @click="addSocial">{{
            tr('添加图标')
          }}</el-button>
        </div>
        <div v-if="form.socials.length" class="bio-social-rows">
          <div v-for="(s, idx) in form.socials" :key="idx" class="bio-social-row" data-testid="bio-social-row">
            <el-select
              v-model="s.platform"
              size="small"
              class="bio-social-row__platform"
              data-testid="bio-social-platform"
            >
              <el-option v-for="p in SOCIAL_PLATFORMS" :key="p.value" :label="p.label" :value="p.value" />
            </el-select>
            <el-input
              v-model="s.url"
              size="small"
              maxlength="2048"
              :placeholder="tr(socialDef(s.platform).hint)"
              data-testid="bio-social-url"
            />
            <el-button
              size="small"
              circle
              type="danger"
              :icon="Delete"
              :aria-label="tr('删除社交图标')"
              @click="removeSocial(idx)"
            />
          </div>
        </div>
        <p v-else class="bio-empty-tip">{{ tr('还没有社交图标，点击「添加图标」开始') }}</p>

        <div class="bio-links-head bio-lead-head">
          <div>
            <strong>{{ tr('留资表单') }}</strong>
            <span class="bio-hint">{{ tr('（开启后访客可在公网页留言，记录在列表「留资」中查看与导出）') }}</span>
          </div>
          <el-switch v-model="form.lead_form_enabled" data-testid="bio-lead-form-switch" />
        </div>
        <div v-if="form.lead_form_enabled" class="bio-form-grid">
          <el-form-item :label="tr('表单标题')">
            <el-input
              v-model="form.lead_form_title"
              maxlength="100"
              :placeholder="tr('联系我')"
              data-testid="bio-lead-form-title"
            />
          </el-form-item>
          <el-form-item :label="tr('表单说明')">
            <el-input
              v-model="form.lead_form_note"
              maxlength="255"
              :placeholder="tr('留下联系方式，我会尽快回复你')"
              data-testid="bio-lead-form-note"
            />
          </el-form-item>
        </div>

        <div class="bio-links-head">
          <div>
            <strong>{{ tr('链接列表') }}</strong>
            <span class="bio-hint">{{ tr('（最多 50 个链接，按展示顺序排列）') }}</span>
          </div>
          <el-button size="small" :icon="Plus" data-testid="bio-add-link" @click="addLink">{{
            tr('添加链接')
          }}</el-button>
        </div>
        <div v-if="form.links.length" class="bio-link-rows">
          <div v-for="(l, idx) in form.links" :key="idx" class="bio-link-row" data-testid="bio-link-row">
            <div class="bio-link-row__order">{{ idx + 1 }}</div>
            <div class="bio-link-row__fields">
              <el-input
                v-model="l.title"
                size="small"
                maxlength="100"
                :placeholder="tr('链接标题')"
                :data-testid="`bio-link-title-${idx}`"
              />
              <el-input
                v-model="l.url"
                size="small"
                maxlength="2048"
                :placeholder="tr('目标地址 https://…')"
                :data-testid="`bio-link-url-${idx}`"
              />
              <el-input
                v-model="l.description"
                size="small"
                maxlength="255"
                :placeholder="tr('补充说明（可选）')"
                :data-testid="`bio-link-desc-${idx}`"
              />
            </div>
            <div class="bio-link-row__ops">
              <el-button
                size="small"
                circle
                :icon="Top"
                :disabled="idx === 0"
                :aria-label="tr('上移')"
                @click="moveLink(idx, -1)"
              />
              <el-button
                size="small"
                circle
                :icon="Bottom"
                :disabled="idx === form.links.length - 1"
                :aria-label="tr('下移')"
                @click="moveLink(idx, 1)"
              />
              <el-button
                size="small"
                circle
                type="danger"
                :icon="Delete"
                :aria-label="tr('删除链接')"
                @click="removeLink(idx)"
              />
            </div>
          </div>
        </div>
        <p v-else class="bio-empty-tip">{{ tr('还没有链接，点击「添加链接」开始') }}</p>
        <p v-if="previewHref" class="bio-preview-tip">
          {{ tr('保存后公网地址：') }}
          <a :href="previewHref" target="_blank" rel="noopener">{{ publicUrl(previewSlug) }}</a>
        </p>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">{{ tr('取消') }}</el-button>
        <el-button type="primary" :loading="saving" data-testid="bio-submit" @click="submit">
          {{ tr('保存') }}
        </el-button>
      </template>
    </el-dialog>

    <!-- v1.32 留资线索 -->
    <el-dialog
      v-model="leadsVisible"
      :title="tr('留资线索') + (leadsPage ? ' · /bio/' + leadsPage.slug : '')"
      width="760px"
      destroy-on-close
    >
      <div class="bio-lead-toolbar">
        <span class="bio-hint">{{ tr('共 {n} 条留资记录', { n: leadsTotal }) }}</span>
        <div class="bio-lead-toolbar__ops">
          <el-button size="small" :icon="Refresh" :loading="leadsLoading" @click="loadLeads(leadsPageNo)">
            {{ tr('刷新') }}
          </el-button>
          <el-button
            v-if="canExportLeads"
            size="small"
            type="primary"
            plain
            :loading="leadsExporting"
            :disabled="!leadsTotal"
            data-testid="bio-leads-export"
            @click="onExportLeads"
          >
            {{ tr('导出 CSV') }}
          </el-button>
        </div>
      </div>
      <el-table
        v-loading="leadsLoading"
        :data="leads"
        :empty-text="tr('暂无留资记录')"
        data-testid="bio-leads-table"
        max-height="420"
      >
        <el-table-column prop="name" :label="tr('称呼')" width="110" show-overflow-tooltip />
        <el-table-column :label="tr('联系方式')" min-width="170">
          <template #default="{ row }">
            <div v-if="row.email" class="bio-lead-line">{{ row.email }}</div>
            <div v-if="row.phone" class="bio-lead-line">{{ row.phone }}</div>
            <span v-if="!row.email && !row.phone">—</span>
          </template>
        </el-table-column>
        <el-table-column prop="message" :label="tr('留言')" min-width="180" show-overflow-tooltip />
        <el-table-column :label="tr('提交时间')" width="150">
          <template #default="{ row }">
            {{ row.created_at ? dayjs(row.created_at).format('YYYY-MM-DD HH:mm') : '—' }}
          </template>
        </el-table-column>
        <el-table-column v-if="canDeleteLead" :label="tr('操作')" width="70">
          <template #default="{ row }">
            <el-button link type="danger" size="small" @click="removeLead(row)">{{ tr('删除') }}</el-button>
          </template>
        </el-table-column>
      </el-table>
      <div v-if="leadsTotal > leadPageSize" class="bio-lead-pager">
        <el-pagination
          small
          layout="prev, pager, next"
          :total="leadsTotal"
          :page-size="leadPageSize"
          :current-page="leadsPageNo"
          @current-change="loadLeads"
        />
      </div>
    </el-dialog>
  </div>
</template>

<style scoped>
.bio-toolbar {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}

.bio-toolbar--end {
  justify-content: flex-end;
}

.bio-heading {
  margin: 0 0 4px;
  font-size: 16px;
  font-weight: 600;
  color: var(--dwz-text, var(--el-text-color-primary));
}

.bio-desc {
  margin: 0;
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--el-text-color-secondary);
}

.bio-toolbar .head-actions {
  display: flex;
  gap: 10px;
  margin-left: auto;
}

.bio-table-card {
  padding: 8px 12px 12px;
}

.bio-slug-link {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12.5px;
  color: var(--el-color-primary);
  text-decoration: none;
}

.bio-slug-link:hover {
  text-decoration: underline;
}

.bio-form-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 14px;
}

.bio-publish-row,
.bio-avatar-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  min-height: 32px;
}

.bio-hint {
  font-size: 12px;
  color: var(--dwz-text-dim, #6b7280);
}

.bio-avatar-row {
  width: 100%;
}

.bio-avatar-preview,
.bio-avatar-placeholder {
  width: 52px;
  height: 52px;
  border-radius: 50%;
  object-fit: cover;
  border: 1px solid var(--el-border-color, #dcdfe6);
}

.bio-avatar-placeholder {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: var(--el-fill-color-light, #f5f7fa);
  color: var(--dwz-text-dim, #6b7280);
}

.bio-file-input {
  display: none;
}

.bio-links-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin: 4px 0 8px;
}

.bio-link-rows {
  display: flex;
  flex-direction: column;
  gap: 10px;
  max-height: 280px;
  overflow-y: auto;
  padding-right: 4px;
}

.bio-link-row {
  display: flex;
  gap: 10px;
  align-items: flex-start;
  padding: 10px;
  border: 1px solid var(--el-border-color-lighter, #ebeef5);
  border-radius: 8px;
}

.bio-link-row__order {
  width: 22px;
  height: 22px;
  flex: 0 0 22px;
  border-radius: 50%;
  background: var(--el-fill-color-light, #f5f7fa);
  color: var(--dwz-text-dim, #6b7280);
  font-size: 12px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  margin-top: 4px;
}

.bio-link-row__fields {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.bio-link-row__ops {
  display: flex;
  gap: 4px;
  flex: 0 0 auto;
}

.bio-empty-tip,
.bio-preview-tip {
  margin: 8px 0 0;
  font-size: 12.5px;
  color: var(--dwz-text-dim, #6b7280);
}

.bio-preview-tip a {
  color: var(--el-color-primary);
  word-break: break-all;
}

/* v1.32 Bio 2.0 */
.bio-section-title {
  margin: 14px 0 8px;
  padding-top: 12px;
  border-top: 1px dashed var(--el-border-color-lighter, #ebeef5);
  font-size: 13px;
  font-weight: 700;
  color: var(--dwz-text, var(--el-text-color-primary));
}

.bio-swatch {
  display: inline-block;
  width: 12px;
  height: 12px;
  margin-right: 8px;
  border-radius: 50%;
  vertical-align: -1px;
  border: 1px solid rgba(15, 23, 42, 0.12);
}

.bio-social-rows {
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: 200px;
  overflow-y: auto;
  padding-right: 4px;
}

.bio-social-row {
  display: flex;
  gap: 8px;
  align-items: center;
}

.bio-social-row__platform {
  width: 140px;
  flex: 0 0 140px;
}

.bio-lead-head {
  margin-top: 16px;
}

.bio-lead-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 10px;
}

.bio-lead-toolbar__ops {
  display: flex;
  gap: 8px;
}

.bio-lead-line {
  font-size: 12.5px;
  line-height: 1.6;
  word-break: break-all;
}

.bio-lead-pager {
  display: flex;
  justify-content: flex-end;
  margin-top: 10px;
}

@media (max-width: 640px) {
  .bio-form-grid {
    grid-template-columns: 1fr;
  }
}
</style>
