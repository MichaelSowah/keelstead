<script setup>
import Dashboard from '../dashboard/Dashboard.vue'
import ActivityJobs from './ActivityJobs.vue'
</script>
<template>
  <Dashboard>
    <template #jobs="{ model }">
      <ActivityJobs :jobs="model.jobs" :paused="model.paused" @details="model.taskDetails" @pause="model.pause" />
    </template>
    <template #footer><div class="review-mark">Design review · Sample data</div></template>
  </Dashboard>
</template>
