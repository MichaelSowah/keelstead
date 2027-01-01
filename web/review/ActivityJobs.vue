<script setup>
import { computed, ref } from 'vue'
import {actorLabel} from '../dashboard/team.js'
import JobsList from '../src/JobsList.vue'
const props = defineProps({ jobs: Array, paused: Boolean })
defineEmits(['pause', 'details'])
const now = Date.now()
const view = ref('all')
const number = ref(1)
const size = ref(25)
const page = computed(() => {
  const filtered = props.jobs.filter((j) => {
    const active = ['Running', 'Waiting', 'Queued'].includes(j.state)
    const review = j.state === 'Review'
    return (
      view.value === 'all' ||
      (view.value === 'active' ? active : view.value === 'review' ? review : !active && !review)
    )
  })
  const end = number.value * size.value
  return {
    total: filtered.length,
    nextCursor: filtered.length > end ? 'more' : '',
    items: filtered.slice(end - size.value, end).map((j) => ({
      id: String(j.id).padStart(8, '0'),
      state: j.state.toLowerCase(),
      source: j.source || 'dashboard',
      operation: j.name,
      siteActive: true,
      domain: j.target,
      submittedAt: new Date(now - j.age * 60000).toISOString(),
      original: j
    }))
  }
})
</script>
<template>
  <div class="activity-jobs">
    <p v-if="paused" class="banner">Queue paused. New captures wait until the queue resumes.</p>
    <JobsList
      embedded
      :jobs="page"
      :number="number"
      :size="size"
      :view="view"
      :disabled="false"
      :now="now"
      @view="
        () => {
          view = $event
          number = 1
        }
      "
      @go="(page, count = size) => { number = page; size = count }"
      @details="$emit('details', $event.original)"
    >
      <template #operation="{ job }">{{ job.operation }} · {{actorLabel(job.original)}}</template>
      <template #tools>
        <UButton class="btn" variant="outline" @click="$emit('pause')">
          {{ paused ? 'Resume queue' : 'Pause queue' }}
        </UButton>
      </template>
    </JobsList>
  </div>
</template>
