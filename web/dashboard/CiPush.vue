<script setup>
// What CI sent last and what became of it. The sentence of the server comes
// first. The output of a command stays in the results of the job.
import { utcTime } from './project.js'
defineProps({ push: { type: Object, required: true } })
const titles = { running: 'CI deploys now', done: 'Deployed by CI', failed: 'The deployment by CI stopped' }
</script>
<template>
  <div :class="push.state === 'failed' ? 'banner' : 'taskReview'">
    <strong>{{ titles[push.state] }}</strong>
    <small class="taskHint">
      {{ [push.commit && push.commit + ', reported by CI', utcTime(push.sentAt)].filter(Boolean).join(' · ') }}</small
    >
    <p v-if="push.message">{{ push.message }}</p>
    <p v-if="push.code">{{ push.why }} <code>{{ push.code }}</code></p>
    <p v-if="push.command">Command <code>{{ push.command }}</code></p>
    <p v-if="push.noBackup">{{ push.noBackup }}</p>
  </div>
</template>
<style scoped>
small {
  display: block;
}
p {
  margin-top: 6px;
}
code {
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
</style>
