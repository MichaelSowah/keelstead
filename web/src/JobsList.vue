<script setup lang="ts">
import { RouterLink } from 'vue-router'
import type { JobPage } from './api'
import { age, jobName, jobTarget, sourceName, statusKind, statusLabel, utc } from './presentation'

defineProps<{ jobs: JobPage; disabled: boolean; now: number }>()
const emit = defineEmits<{ more: [] }>()
const held = (state: string) => ['review', 'switched', 'incompatible'].includes(state)
</script>

<template>
  <div class="server-lead"><h1>Activity</h1><p>Review jobs on this server, from the dashboard or the terminal.</p></div>
  <section class="card">
    <div class="panel-head"><h2>Jobs</h2><span class="count">{{ jobs.items.length }}</span></div>
    <table v-if="jobs.items.length" class="jobs" aria-label="Jobs">
      <thead><tr><th>Operation</th><th>Target</th><th>Requested</th><th>Status</th><th>Actions</th></tr></thead>
      <tbody><tr v-for="item in jobs.items" :key="item.id">
        <td data-label="Operation"><span><strong>{{ jobName(item) }}</strong>
          <small>#{{ item.id.slice(0, 8) }} · {{ sourceName(item.source) }}<template v-if="item.revision"> · r{{ item.revision }}</template></small></span></td>
        <td data-label="Target"><span :class="{ faint: !item.siteActive }">{{ jobTarget(item) }}</span></td>
        <td data-label="Requested"><time v-if="item.submittedAt" :datetime="item.submittedAt" :title="utc(item.submittedAt)">{{ age(item.submittedAt, now) }}</time><span v-else>Unknown</span></td>
        <td data-label="Status"><span class="status" :data-state="statusKind(item.state)">{{ statusLabel(item.state) }}<small v-if="item.acknowledged">Acknowledged</small></span></td>
        <td><RouterLink class="link" :to="'/jobs/' + item.id" :aria-label="(held(item.state) && !item.acknowledged ? 'Review ' : 'Details for ') + jobName(item) + ' ' + item.id.slice(0, 8)">
          {{ held(item.state) && !item.acknowledged ? 'Review' : 'Details' }}</RouterLink></td>
      </tr></tbody>
    </table>
    <p v-else class="empty">No jobs yet.</p>
    <div v-if="jobs.nextCursor" class="panel-note">
      <div class="pages"><UButton variant="outline" :disabled="disabled" @click="emit('more')">Load more</UButton></div>
    </div>
  </section>
</template>
