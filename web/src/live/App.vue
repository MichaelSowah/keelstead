<script setup>
import Dashboard from '../../dashboard/Dashboard.vue'
import LiveJobs from './LiveJobs.vue'
import AddSite from './AddSite.vue'
// Release builds record the commit and where to get its source (AGPL-3.0-only).
const revision = import.meta.env.VITE_REVISION
const source = import.meta.env.VITE_SOURCE
</script>
<template>
  <Dashboard>
    <template #walkthrough="{ area }"><AddSite v-if="area === 'add-site'" /></template>
    <template #jobs><LiveJobs /></template>
    <template #footer>
      <div v-if="revision && source" class="review-mark">
        <ULink :to="source" rel="noreferrer">Source · {{ revision.slice(0, 12) }}</ULink>
      </div>
    </template>
  </Dashboard>
</template>
