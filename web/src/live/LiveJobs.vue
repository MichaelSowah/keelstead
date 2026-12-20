<script setup>
// The approved Activity jobs on the management API: the shared jobs table,
// its status views and cursor pages. Details open the approved dialog.
import JobsList from '../JobsList.vue'
import { useDashboard } from '../../dashboard/context.js'
import { jobControls } from './source.js'
const { s, pause, taskDetails, off } = useDashboard()
</script>
<template>
  <div class="activity-jobs">
    <JobsList
      v-if="s.jobPage"
      embedded
      :jobs="s.jobPage"
      :number="s.jobNumber"
      :size="s.jobSize"
      :view="s.jobView"
      :disabled="s.jobBusy"
      :now="s.now"
      @view="jobControls.choose"
      @go="jobControls.page"
      @details="taskDetails"
    >
      <template #tools>
        <UButton class="btn" variant="outline" v-bind="off('pause')" @click="pause">Pause queue</UButton>
      </template>
    </JobsList>
    <p v-else-if="s.jobBusy" role="status">Loading jobs…</p>
  </div>
</template>
