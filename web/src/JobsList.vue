<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { jobViews, type JobPage, type JobView } from './api'
import { age, jobName, jobTarget, sourceName, statusKind, statusLabel, utc, viewNames } from './presentation'

const props = defineProps<{ jobs: JobPage; view: JobView; disabled: boolean; now: number }>()
const emit = defineEmits<{ view: [view: JobView]; more: [] }>()
const empty = { all: 'No jobs yet.', active: 'No jobs are queued or running.', review: 'No jobs need review.', finished: 'No finished jobs.' }
const held = (state: string) => ['review', 'switched', 'incompatible'].includes(state)
// Search covers loaded rows only, like the Sites page.
const search = ref('')
const viewItems = jobViews.map(value => ({ label: viewNames[value], value }))
watch(() => props.view, () => { search.value = '' })
const shown = computed(() => {
  const term = search.value.trim().toLowerCase()
  return term ? props.jobs.items.filter(item => [jobName(item), jobTarget(item), sourceName(item.source), item.id, statusLabel(item.state)]
    .join(' ').toLowerCase().includes(term)) : props.jobs.items
})
</script>

<template>
  <div class="server-lead"><h1>Activity</h1><p>Review jobs on this server, from the dashboard or the terminal.</p></div>
  <div class="tools">
    <label class="find"><UIcon name="i-lucide-search" />
      <input type="search" v-model="search" placeholder="Search loaded jobs…" aria-label="Search loaded jobs">
    </label>
    <USelect :model-value="view" :items="viewItems" aria-label="Filter jobs by status" class="ks-select" variant="none" :disabled="disabled"
      icon="i-lucide-list-filter" trailing-icon="i-lucide-chevron-down" selected-icon="i-lucide-check"
      :content="{ align: 'start', sideOffset: 4 }" :ui="{ content: 'ks-choices' }" @update:model-value="(v: JobView) => emit('view', v)" />
  </div>
  <section class="card">
    <div class="panel-head"><h2>Jobs</h2><span class="count">{{ shown.length }}</span></div>
    <table v-if="shown.length" class="jobs" aria-label="Jobs">
      <thead><tr><th>Operation</th><th>Target</th><th>Requested</th><th>Status</th><th>Actions</th></tr></thead>
      <tbody><tr v-for="item in shown" :key="item.id">
        <td data-label="Operation"><span><strong>{{ jobName(item) }}</strong>
          <small>#{{ item.id.slice(0, 8) }} · {{ sourceName(item.source) }}<template v-if="item.revision"> · r{{ item.revision }}</template></small></span></td>
        <td data-label="Target"><span :class="{ faint: !item.siteActive }">{{ jobTarget(item) }}</span></td>
        <td data-label="Requested"><time v-if="item.submittedAt" :datetime="item.submittedAt" :title="utc(item.submittedAt)">{{ age(item.submittedAt, now) }}</time><span v-else>Unknown</span></td>
        <td data-label="Status"><span class="status" :data-state="statusKind(item.state)">{{ statusLabel(item.state) }}<small v-if="item.acknowledged">Acknowledged</small></span></td>
        <td><RouterLink class="link" :to="'/jobs/' + item.id" :aria-label="(held(item.state) && !item.acknowledged ? 'Review ' : 'Details for ') + jobName(item) + ' ' + item.id.slice(0, 8)">
          {{ held(item.state) && !item.acknowledged ? 'Review' : 'Details' }}</RouterLink></td>
      </tr></tbody>
    </table>
    <p v-else-if="search && jobs.items.length" class="empty">No loaded jobs match your search.</p>
    <p v-else class="empty">{{ jobs.nextCursor ? 'No matching jobs in this part of the history. Load more to keep looking.' : empty[view] }}</p>
    <div v-if="jobs.nextCursor" class="panel-note">
      <div class="pages"><UButton variant="outline" :disabled="disabled" @click="emit('more')">Load more</UButton></div>
    </div>
  </section>
</template>
