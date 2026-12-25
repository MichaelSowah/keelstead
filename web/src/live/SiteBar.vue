<script setup>
// The approved site buttons, with the running change and its result below.
import { computed } from 'vue'
import { useDashboard } from '../../dashboard/context.js'
import '../../dashboard/styles/flow.css'

const { curr, s, deploy, backup, rollback, off, openSite, publishSite, siteProgress } = useDashboard()
const result = computed(() => s.update.results[curr.value.id])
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
  <div v-if="result" class="reviewResults">
    <div class="reviewResult" role="status">
      <Icon :name="{ working: 'loader', done: 'circle-check' }[result.kind] || 'triangle-alert'" :class="{ spin: working }" :size="17" />
      <span>{{ result.text }}</span>
      <UButton v-if="result.retry" variant="link" class="link" @click="result.retry()">Retry same request</UButton>
      <UButton v-else-if="result.job && (result.update || result.kind === 'review')" variant="link" class="link" @click="siteProgress(curr, result)">
        {{ working ? 'View progress' : result.kind === 'review' ? 'View job' : 'View details' }}
      </UButton>
      <UButton v-if="!working" variant="link" class="ic" aria-label="Dismiss result" @click="delete s.update.results[curr.id]"><Icon name="x" :size="15" /></UButton>
    </div>
  </div>
</template>
