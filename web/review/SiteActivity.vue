<script setup>
import { computed } from 'vue'
import { useDashboard } from '../dashboard/context.js'
const { curr, s, when, taskDetails } = useDashboard()
const recent = computed(() =>
  s.jobs.filter((j) => j.target === curr.value.name || j.target === curr.value.previewAddress).slice(0, 4)
)
</script>
<template>
  <div class="card flowActivity" v-if="recent.length">
    <h2>Recent activity</h2>
    <UButton v-for="entry in recent" :key="entry.id" variant="link" @click="taskDetails(entry)">
      <Icon
        :name="entry.state === 'Succeeded' ? 'circle-check' : entry.state === 'Running' ? 'loader' : 'circle-alert'"
        :class="{ spin: entry.state === 'Running' }"
        :size="16"
      />
      <strong>{{ entry.name }}</strong>
      <span>{{ entry.state }}</span>
      <span>{{ when(entry.age) }}</span>
      <Icon name="chevron-right" :size="15" />
    </UButton>
  </div>
</template>
