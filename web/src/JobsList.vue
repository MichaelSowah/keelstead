<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { TableColumn } from '@nuxt/ui'
import { jobViews, type JobPage, type JobSummary, type JobView } from './api'
import ListPager from './ListPager.vue'
import { age, jobName, jobTarget, sourceName, statusKind, statusLabel, utc, viewNames } from './presentation'

const props = defineProps<{ jobs: JobPage; number: number; size: number; view: JobView; disabled: boolean; now: number; embedded?: boolean }>()
const emit = defineEmits<{ view: [view: JobView]; go: [page: number, size?: number]; details: [job: JobSummary] }>()
const empty = { all: 'No jobs yet.', active: 'No jobs are queued or running.', review: 'No jobs need review.', finished: 'No finished jobs.' }
const held = (state: string) => ['review', 'switched', 'incompatible'].includes(state)
// Search covers the page on screen, like the Sites page.
const search = ref('')
const viewItems = jobViews.map(value => ({ label: viewNames[value], value }))
watch(() => props.view, () => { search.value = '' })
watch(() => props.jobs, () => { search.value = '' })
const columns: TableColumn<JobSummary>[] = [
  { id: 'operation', header: 'Operation' },
  { id: 'target', header: 'Target' },
  { id: 'requested', header: 'Requested' },
  { id: 'status', header: 'Status' },
  { id: 'actions', header: 'Actions' }
]
const shown = computed(() => {
  const term = search.value.trim().toLowerCase()
  return term ? props.jobs.items.filter(item => [jobName(item), jobTarget(item), sourceName(item.source), item.id, statusLabel(item.state)]
    .join(' ').toLowerCase().includes(term)) : props.jobs.items
})
const emptyText = computed(() => search.value && props.jobs.items.length ? 'No jobs on this page match your search.'
  : props.jobs.nextCursor ? 'No matching jobs on this page. Try the next page.' : empty[props.view])
</script>

<template>
  <div v-if="!embedded" class="server-lead"><h1>Activity</h1><p>Review jobs on this server, from the dashboard or the terminal.</p></div>
  <div class="tools">
    <UInput v-model="search" class="find" type="search" icon="i-lucide-search" variant="none"
      placeholder="Search this page…" aria-label="Search jobs on this page" />
    <USelect :model-value="view" :items="viewItems" aria-label="Filter jobs by status" class="ks-select" variant="none" :disabled="disabled"
      icon="i-lucide-list-filter" trailing-icon="i-lucide-chevron-down" selected-icon="i-lucide-check"
      :content="{ align: 'start', sideOffset: 4 }" :ui="{ content: 'ks-choices' }" @update:model-value="(v: JobView) => emit('view', v)" />
    <slot name="tools" />
  </div>
  <UCard :ui="{ root: 'card', header: 'panel-head', footer: 'panel-note' }">
    <template #header><h2>Jobs</h2><UBadge class="count" color="neutral" variant="soft">{{ shown.length }}</UBadge></template>
    <UTable class="jobs" :data="shown" :columns="columns" :empty="emptyText">
      <template #operation-cell="{ row: { original: item } }">
        <span><strong><slot name="operation" :job="item">{{ jobName(item) }}</slot></strong>
          <small>#{{ item.id.slice(0, 8) }} · {{ sourceName(item.source) }}<template v-if="item.revision"> · r{{ item.revision }}</template></small></span>
      </template>
      <template #target-cell="{ row: { original: item } }"><span :class="{ faint: !item.siteActive }">{{ jobTarget(item) }}</span></template>
      <template #requested-cell="{ row: { original: item } }">
        <time v-if="item.submittedAt" :datetime="item.submittedAt" :title="utc(item.submittedAt)">{{ age(item.submittedAt, now) }}</time>
        <span v-else>Unknown</span>
      </template>
      <template #status-cell="{ row: { original: item } }">
        <UBadge class="status" :data-state="statusKind(item.state)" color="neutral" variant="soft">
          {{ statusLabel(item.state) }}<small v-if="item.acknowledged">Acknowledged</small>
        </UBadge>
      </template>
      <template #actions-cell="{ row: { original: item } }">
        <UButton class="link" variant="link" :to="embedded ? undefined : '/jobs/' + item.id" @click="embedded && emit('details',item)"
          :aria-label="(held(item.state) && !item.acknowledged ? 'Review ' : 'Details for ') + jobName(item) + ' ' + item.id.slice(0, 8)">
          {{ held(item.state) && !item.acknowledged ? 'Review' : 'Details' }}</UButton>
      </template>
    </UTable>
    <template v-if="jobs.total" #footer>
      <ListPager kind="Job" :number="number" :size="size" :total="jobs.total" :more="!!jobs.nextCursor"
        :disabled="disabled" @go="n => emit('go', n)" @resize="value => emit('go', 1, value)" />
    </template>
  </UCard>
</template>
