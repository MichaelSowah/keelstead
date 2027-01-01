<script setup>
import Dashboard from '../../dashboard/Dashboard.vue'
import LiveJobs from './LiveJobs.vue'
import AddSite from './AddSite.vue'
import UpdateSite from './UpdateSite.vue'
import SiteBar from './SiteBar.vue'
import WordPressPages from './WordPressPages.vue'
import SiteData from './SiteData.vue'
import PrivateBanner from './PrivateBanner.vue'
import LiveActivity from './LiveActivity.vue'
import QrCode from './QrCode.vue'
// Release builds record the commit and where to get its source (AGPL-3.0-only).
const revision = import.meta.env.VITE_REVISION
const source = import.meta.env.VITE_SOURCE
</script>
<template>
  <Dashboard>
    <template #walkthrough="{ area }">
      <SiteData />
      <AddSite v-if="area === 'add-site'" />
      <UpdateSite v-else-if="area === 'update'" />
      <WordPressPages v-else-if="area === 'wordpress'" />
    </template>
    <template #siteActions><SiteBar /></template>
    <template #overview><PrivateBanner /></template>
    <template #activity><LiveActivity /></template>
    <template #qr="{ otpauth }"><QrCode :text="otpauth" /></template>
    <template #jobs><LiveJobs /></template>
    <template #footer>
      <div v-if="revision && source" class="review-mark">
        <ULink :to="source" rel="noreferrer">Source · {{ revision.slice(0, 12) }}</ULink>
      </div>
    </template>
  </Dashboard>
</template>
