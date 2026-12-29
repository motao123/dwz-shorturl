<script setup lang="ts">
import { computed, nextTick, onMounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import BioPagesManager from '@/components/BioPagesManager.vue'
import { t } from '@/i18n'
import { uploadOGImage } from '@/api/short-urls'
import {
  listBioPages,
  getBioPage,
  createBioPage,
  updateBioPage,
  deleteBioPage,
  listBioLeads,
  deleteBioLead,
  exportBioLeads
} from '@/api/bio'

const route = useRoute()
const router = useRouter()
const autoCreate = computed(() => route.query.new === '1')

/** 顶栏「新建个人主页」带 ?new=1 进入：打开创建弹窗后清理地址栏参数 */
function clearNewQuery() {
  if (route.query.new !== '1') return
  const query = { ...route.query }
  delete query.new
  void router.replace({ path: route.path, query, hash: route.hash })
}
onMounted(() => {
  if (autoCreate.value) void nextTick(clearNewQuery)
})
watch(autoCreate, (open) => {
  if (open) void nextTick(clearNewQuery)
})

/** 导出留资线索 CSV 并触发下载（管理台） */
async function exportAdminBioLeads(id: number, slug?: string) {
  const blob = await exportBioLeads(id)
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `bio-${slug || id}-leads.csv`
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
</script>

<template>
  <div class="app-page bio-admin">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">{{ t('个人主页') }}</h1>
        <p class="app-page__desc">
          {{
            t(
              '把多个链接、社交图标与留资表单聚合到 /bio/:slug 公网主页，适合社媒简介与个人名片；每个链接的点击都会单独计数。'
            )
          }}
        </p>
      </div>
    </div>
    <BioPagesManager
      :load-pages="listBioPages"
      :get="getBioPage"
      :create="createBioPage"
      :update="updateBioPage"
      :remove="deleteBioPage"
      :upload-avatar="uploadOGImage"
      :list-leads="listBioLeads"
      :delete-lead="deleteBioLead"
      :export-leads="exportAdminBioLeads"
      :translate="t"
      :auto-create="autoCreate"
      heading-hidden
    />
  </div>
</template>
