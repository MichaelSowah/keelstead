<script setup>
// The approved notice of a private site. Its button opens the preview.
import { useDashboard } from '../../dashboard/context.js'
import { denied } from '../../dashboard/team.js'
import '../../dashboard/styles/flow.css'
const { curr, s, openSite } = useDashboard()
</script>
<template>
  <div v-if="curr.privatePreview && !curr.registered" class="flowBanner card">
    <Icon name="lock-keyhole" :size="19" />
    <div>
      <strong>Only you can open this site</strong>
      <p>Check the private preview before you put it online.</p>
    </div>
    <UButton class="btn" variant="link" :disabled="curr.stopped || s.rights?.readOnly" :title="s.rights?.readOnly ? denied : undefined" @click="openSite(curr)">Open preview</UButton>
  </div>
</template>
