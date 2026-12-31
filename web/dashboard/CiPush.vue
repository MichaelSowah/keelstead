<script setup>
// What CI sent last and what became of it. The sentence of the server comes
// first. The output of a command stays in the results of the job.
import { fileRefusal, utcTime } from './project.js'
import CopyCommand from './CopyCommand.vue'
defineProps({ push: { type: Object, required: true }, check: Object, type: Number })
const from = (push) => [push.keyName, push.commit && push.commit + ', reported by CI'].filter(Boolean).join(', ')
const titles = { running: 'CI deploys now', done: 'Deployed by CI', failed: 'The deployment by CI stopped' }
</script>
<template>
  <div :class="push.state === 'failed' ? 'banner' : 'taskReview'">
    <strong>{{ titles[push.state] }}</strong>
    <small class="taskHint">
      {{ [from(push), utcTime(push.sentAt)].filter(Boolean).join(' · ') }}</small
    >
    <p v-if="push.message">{{ push.message }}</p>
    <p v-if="push.code">{{ push.why }} <code>{{ push.code }}</code></p>
    <template v-if="check">
      <p>{{ fileRefusal(check, type) }}</p>
      <CopyCommand v-if="check.command" :command="check.command" />
    </template>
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
p > code {
  display: inline;
  margin: 0;
  padding: 0;
  background: none;
  color: inherit;
  overflow-wrap: anywhere;
}
</style>
