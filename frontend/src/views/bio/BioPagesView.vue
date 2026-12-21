<script setup lang="ts">
import BioPagesManager from '@/components/BioPagesManager.vue'
import { t } from '@/i18n'
import { uploadOGImage } from '@/api/short-urls'
import { listBioPages, getBioPage, createBioPage, updateBioPage, deleteBioPage } from '@/api/bio'
</script>

<template>
  <div class="app-page bio-admin">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">{{ t('个人主页') }}</h1>
        <p class="app-page__desc">
          {{ t('把多个链接聚合到 /bio/:slug 公网主页，适合社媒简介与个人名片；每个链接的点击都会单独计数。') }}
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
      :translate="t"
      heading-hidden
    />
  </div>
</template>
