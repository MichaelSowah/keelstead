<script setup>
import Dashboard from '../../dashboard/Dashboard.vue'
import LiveJobs from './LiveJobs.vue'
</script>
<template>
  <Dashboard>
    <template #jobs><LiveJobs /></template>
  </Dashboard>
</template>
