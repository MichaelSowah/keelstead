<script setup>
import { computed } from 'vue'
import { useDashboard } from '../../dashboard/context.js'
import { age, jobName, pending, statusLabel } from '../presentation'

const { curr, s, taskDetails } = useDashboard()
const recent = computed(() => (s.update.recent.site === curr.value.id ? s.update.recent.items : []))
</script>
<template>
  <div class="card flowActivity" v-if="recent.length">
    <h2>Recent activity</h2>
    <UButton v-for="job in recent" :key="job.id" variant="link" @click="taskDetails(job)">
      <Icon :name="job.state === 'succeeded' ? 'circle-check' : pending(job.state) ? 'loader' : 'circle-alert'" :class="{ spin: pending(job.state) }" :size="16" />
      <strong>{{ jobName(job) }}</strong>
      <span>{{ statusLabel(job.state) }}</span>
      <span>{{ age(job.submittedAt, Date.now()) }}</span>
      <Icon name="chevron-right" :size="15" />
    </UButton>
  </div>
</template>
