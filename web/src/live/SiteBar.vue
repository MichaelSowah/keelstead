<script setup>
// The approved site buttons, with the running change and its result below.
import DatabaseNotice from '../../dashboard/DatabaseNotice.vue'
import DatabaseTransfers from '../../dashboard/DatabaseTransfers.vue'
import { unfinishedDatabase } from '../../dashboard/database.js'
import SiteResult from '../../dashboard/SiteResult.vue'
import { computed } from 'vue'
import { useDashboard } from '../../dashboard/context.js'
import '../../dashboard/styles/flow.css'

const { curr, s, deploy, backup, rollback, off, openSite, publishSite } = useDashboard()
const result = computed(() => s.update.results[curr.value.id])
const transfers = computed(() => s.page === 'Database' && s.flow.transfers.some((t) => t.siteId === curr.value.id))
const working = computed(() => result.value?.kind === 'working')
const reason = computed(() => (working.value ? 'Wait for the running change to finish.' : undefined))
</script>
<template>
  <div class="row wrap flowActions">
    <template v-if="s.page === 'Overview'">
      <UButton v-if="curr.rev > 0" variant="link" color="neutral" class="btn" :disabled="working" :title="reason" @click="rollback(curr)">Roll back</UButton>
    </template>
    <UButton variant="link" color="neutral" class="btn" @click="backup(curr)"
      :disabled="s.page === 'Backups' && ((curr.capture && !curr.capture.done) || s.error?.site === curr.id)">
      <Icon name="cloud-upload" /> {{ curr.capture && !curr.capture.done ? 'Backup in progress' : 'Back up' }}
    </UButton>
    <template v-if="s.page === 'Overview'">
      <UButton variant="link" color="neutral" :class="curr.stopped || curr.registered ? 'primary' : 'btn'" v-bind="off('deploy')"
        :disabled="working || off('deploy').disabled" :title="reason" @click="deploy(curr)"><Icon name="rocket" /> Deploy</UButton>
      <UButton v-if="curr.privatePreview && !curr.registered" variant="link" color="neutral" class="primary"
        :disabled="working || curr.stopped" :title="reason || (curr.stopped ? 'Start the site first.' : undefined)" @click="publishSite(curr)">
        <Icon name="globe" /> Put online
      </UButton>
      <UButton v-else-if="!curr.stopped && !curr.registered" variant="link" color="neutral" class="primary" @click="openSite(curr)">
        <Icon name="arrow-up-right" /> Visit site
      </UButton>
    </template>
  </div>
  <div v-if="unfinishedDatabase(curr) || transfers" class="reviewResults"><DatabaseNotice /><DatabaseTransfers /></div>
  <SiteResult />
</template>
