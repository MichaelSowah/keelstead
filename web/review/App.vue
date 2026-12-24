<script setup>
import Dashboard from '../dashboard/Dashboard.vue'
import ReviewMenu from './ReviewMenu.vue'
import Walkthrough from './Walkthrough.vue'
import SiteActivity from './SiteActivity.vue'
import SiteActions from './SiteActions.vue'
import ActivityJobs from './ActivityJobs.vue'
</script>
<template>
  <Dashboard>
    <template #walkthrough><Walkthrough /></template>
    <template #siteActions><SiteActions /></template>
    <template #overview><SiteActions overview /></template>
    <template #activity><SiteActivity /></template>
    <template #jobs="{ model }">
      <ActivityJobs :jobs="model.jobs" :paused="model.paused" @details="model.taskDetails" @pause="model.pause" />
    </template>
    <template #footer><ReviewMenu /></template>
  </Dashboard>
</template>
