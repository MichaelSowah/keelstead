<script setup lang="ts">
import { RouterLink } from 'vue-router'
import { jobViews, type JobPage, type JobView } from './api'
import { age, jobName, jobTarget, sourceName, statusKind, statusLabel, utc, viewNames } from './presentation'

defineProps<{ jobs: JobPage; view: JobView; disabled: boolean; now: number }>()
const emit = defineEmits<{ view: [view: JobView]; more: [] }>()
const empty = { all: 'No jobs yet.', active: 'No jobs are queued or running.', review: 'No jobs need review.', finished: 'No finished jobs.' }
const held = (state: string) => ['review', 'switched', 'incompatible'].includes(state)
</script>

<template>
  <div class="server-lead"><h1>Activity</h1><p>Review jobs on this server, from the dashboard or the terminal.</p></div>
  <div class="filter-tabs" role="group" aria-label="Filter jobs">
    <button v-for="choice in jobViews" :key="choice" :aria-pressed="view === choice" :disabled="disabled"
      @click="emit('view', choice)">{{ viewNames[choice] }}</button>
  </div>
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
    <p v-else class="empty">{{ jobs.nextCursor ? 'No matching jobs in this part of the history. Load more to keep looking.' : empty[view] }}</p>
    <div v-if="view === 'review' || jobs.nextCursor" class="panel-note">
      <p v-if="view === 'review'">Review and acknowledge holds with <code>keelstead agent status</code> on the server.</p>
      <div class="pages" v-if="jobs.nextCursor"><UButton variant="outline" :disabled="disabled" @click="emit('more')">Load more</UButton></div>
    </div>
  </section>
</template>
