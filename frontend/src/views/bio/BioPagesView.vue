<script setup lang="ts">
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
      heading-hidden
    />
  </div>
</template>
