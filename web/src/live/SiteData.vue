<script setup>
// The forms for a site's variables and databases, and what its saved
// variables still wait for.
import { computed, ref } from 'vue'
import { useDashboard } from '../../dashboard/context.js'
import DatabaseDialog from '../../dashboard/DatabaseDialog.vue'
import VariableEditor from '../../dashboard/VariableEditor.vue'
import { forgetSetting, pendingSettings } from './runtime'
import OperatorPassword from './OperatorPassword.vue'
import '../../dashboard/styles/flow.css'

const { curr, s, siteProgress } = useDashboard()
const flow = s.flow
const shown = computed(() => curr.value?.container && curr.value.detailLoaded && s.area === 'site' && s.page === 'Environment')
const view = computed(() => flow.changes[curr.value.id])
const working = computed(() => view.value?.kind === 'working')
const waits = computed(() => {
  const site = curr.value
  if (working.value || !site.stored?.pending || site.privateRecovery) return null
  if (site.registered) return { title: 'Waiting for the first deployment', text: 'The first deployment uses the saved settings.' }
  if (site.stopped) return { title: 'Waiting for site start', text: 'Changes apply when you start the site.' }
  return { title: 'Restart required', text: 'The running site still uses the previous settings.', restart: true,
    blocked: site.staging ? 'Deploy this copy again to apply them.' : flow.deploying(site) ? 'Restart after this deployment finishes.' : '' }
})
const restarting = computed(() => s.update.results[curr.value.id]?.kind === 'working')
const reminders = computed(() => (flow.variable ? [] : pendingSettings(curr.value.id)))
const managed = computed(() => (curr.value.stored?.managed || []).filter((name) => !curr.value.vars.some((v) => v.name === name)))
// The reminder that was looked up last, and what the server said.
const asked = ref({ key: '', text: '' })
async function find(key) {
  asked.value = { key, text: 'Checking…' }
  const found = await flow.findSetting(curr.value, key)
  asked.value = found ? { key: '', text: '' } : { key, missing: found === false, text: found === false
    ? 'No job found yet. Check Activity before submitting again. Dismissing this reminder does not cancel work in flight.'
    : 'Cannot check the original request right now. Try again later.' }
}
</script>
<template>
  <DatabaseDialog v-if="flow.database" :model="flow.database" @close="flow.closeDatabase()">
    <template #password><OperatorPassword v-if="!flow.retry" v-model="flow.password" /></template>
  </DatabaseDialog>
  <VariableEditor v-if="flow.variable">
    <template #password><OperatorPassword v-if="!flow.retry" v-model="flow.password" /></template>
  </VariableEditor>
  <Teleport v-if="shown" :key="curr.id" defer to="#variables">
    <p v-if="managed.length" class="pad">Managed by Keelstead · {{ managed.join(', ') }}</p>
  </Teleport>
  <Teleport v-if="shown" :key="'notes' + curr.id" defer to="#variable-notes">
    <div v-for="{ key } in reminders" :key="key" class="reviewEnvironment" role="status">
      <div>
        <strong>Unconfirmed variable change · {{ key.slice(0, 8) }}</strong>
        <p>{{ asked.key === key ? asked.text : 'The server did not answer. Find out whether it was saved.' }}</p>
      </div>
      <UButton variant="link" class="btn" @click="find(key)">Find original job</UButton>
      <UButton v-if="asked.key === key && asked.missing" variant="link" class="btn" @click="forgetSetting(curr.id, key)">Dismiss reminder</UButton>
    </div>
    <div v-if="view || waits" class="reviewEnvironment" role="status">
      <Icon v-if="working" name="loader" class="spin" :size="17" />
      <div>
        <strong v-if="waits">{{ waits.title }}</strong>
        <p v-if="view">{{ view.text }}</p>
        <p v-if="waits">{{ waits.text }}</p>
        <p v-if="waits?.blocked">{{ waits.blocked }}</p>
      </div>
      <UButton v-if="view?.kind === 'review'" variant="link" class="btn" @click="siteProgress(curr, view)">View job</UButton>
      <UButton v-if="waits?.restart" variant="link" class="btn" :disabled="!!waits.blocked || restarting" @click="flow.restart(curr)">Restart now</UButton>
      <UButton v-else-if="view && !working" variant="link" class="ic" aria-label="Dismiss variable result" @click="delete flow.changes[curr.id]"><Icon name="x" /></UButton>
    </div>
  </Teleport>
</template>
