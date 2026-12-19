<script setup lang="ts">
import { RouterLink } from 'vue-router'
import { jobViews, type JobPage, type JobView } from './api'
import { jobTarget, operationName, sourceName, statusKind, statusLabel, utc, viewNames } from './presentation'
import { stateIcons } from './icons'

defineProps<{ jobs: JobPage; view: JobView; disabled: boolean }>()
const emit = defineEmits<{ view: [view: JobView]; more: [] }>()
const empty = { all: 'No jobs yet.', active: 'No jobs are queued or running.', review: 'No jobs need review.', finished: 'No finished jobs.' }
</script>

<template>
  <div class="title"><h1>Server</h1></div>
  <nav class="tabs" aria-label="Server sections">
    <RouterLink to="/server/activity" aria-current="page" class="chosen">Activity</RouterLink>
  </nav>
  <div class="heading">
    <h2>Jobs</h2><span class="count">{{ jobs.items.length }} shown</span>
    <div class="segmented" role="group" aria-label="Job filters">
      <button v-for="choice in jobViews" :key="choice" :aria-pressed="view === choice" :disabled="disabled"
        @click="emit('view', choice)">{{ viewNames[choice] }}</button>
    </div>
  </div>
  <p class="lead">Every queued job on this server, from the dashboard or the terminal. Read only: review and acknowledge holds with <code>keelstead agent status</code>.</p>
  <div v-if="jobs.items.length" class="card">
    <table class="jobs" aria-label="Jobs">
      <thead><tr><th>Job</th><th>Site</th><th>Source</th><th>Status</th><th>Submitted</th></tr></thead>
      <tbody><tr v-for="item in jobs.items" :key="item.id">
        <td><RouterLink class="domain" :to="'/jobs/' + item.id">{{ operationName(item.operation) }}
          <small v-if="item.revision">r{{ item.revision }}</small></RouterLink></td>
        <td :class="{ faint: !item.siteActive }">{{ jobTarget(item) }}</td>
        <td>{{ sourceName(item.source) }}</td>
        <td><span class="status" :data-state="statusKind(item.state)"><UIcon :name="stateIcons[statusKind(item.state)]" />{{ statusLabel(item.state) }}</span>
          <small v-if="item.acknowledged"> Acknowledged</small></td>
        <td><time v-if="item.submittedAt" :datetime="item.submittedAt">{{ utc(item.submittedAt) }}</time><span v-else>Unknown</span></td>
      </tr></tbody>
    </table>
  </div>
  <p v-else-if="!jobs.nextCursor" class="card empty">{{ empty[view] }}</p>
  <p v-else class="card empty">No matching jobs in this part of the history. Load more to keep looking.</p>
  <div class="pages" v-if="jobs.nextCursor">
    <UButton variant="outline" :disabled="disabled" @click="emit('more')">Load more</UButton>
  </div>
</template>
