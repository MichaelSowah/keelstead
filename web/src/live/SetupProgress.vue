<script setup>
// Creating a site, on the server's own stages. Closing the page leaves the job
// running. A setup that stopped continues with only what is left.
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useDashboard } from '../../dashboard/context.js'
import { keyError, valueError } from '../../dashboard/siteDraft.js'
import CommandResults from '../../dashboard/CommandResults.vue'
import EnvImport from '../../dashboard/EnvImport.vue'
import OperatorPassword from './OperatorPassword.vue'
import AdministratorPassword from '../../dashboard/AdministratorPassword.vue'
import { privateWarning } from '../../dashboard/proxy.js'

const { s, go } = useDashboard()
const flow = computed(() => s.setup)
const v = computed(() => flow.value.view)
const labels = { continue: 'Continue', change: 'Change settings', job: 'View job', overview: 'Open site' }
const icons = { done: 'circle-check', running: 'loader', failed: 'circle-alert', unknown: 'circle-question-mark' }
const given = reactive({ values: {}, key: '', password: '', blank: false })
const importing = ref(false)
// It stays in its own field and nowhere else.
const admin = ref()
function clear() { admin.value?.clear(); Object.assign(given, { values: {}, key: '', password: '', blank: false }); importing.value = false }
// Only the names that are asked for again.
function fill({ rows }) {
  for (const r of rows) if (r.key) given.key = r.value
    else given.values[r.name] = r.value
  closeImport()
}
const opener = ref()
function closeImport() {
  importing.value = false
  nextTick(() => opener.value?.$el?.focus())
}
const context = computed(() => {
  const { variables, key } = flow.value.needs
  return { asked: key ? [...variables, 'APP_KEY'] : variables, laravel: !!key, adding: true }
})
watch(() => [flow.value.job, flow.value.needs], ([job, needs], [before]) => { if (job !== before || !needs) clear() })
async function proceed() {
  const { needs } = flow.value
  const wrong = needs.variables.map((name) => given.values[name] ? valueError(name, given.values[name]) : given.blank ? '' : 'Enter a value for ' + name + '.').find(Boolean)
    || needs.key && keyError(given.key)
  if (wrong && !flow.value.retry) return (flow.value.problem = wrong)
  const sent = { values: Object.fromEntries(needs.variables.map((name) => [name, given.values[name] || ''])), key: given.key, password: given.password, ...(needs.admin && !flow.value.retry && { adminPassword: admin.value.value() }) }
  given.password = ''
  await flow.value.proceed(sent)
  if (!flow.value.problem) admin.value?.clear()
}
</script>
<template>
  <div class="flowNarrow">
    <UButton class="link backLink" variant="link" @click="go()"><Icon name="arrow-left" /> Sites</UButton>
    <p v-if="!v && !flow.problem" role="status">Loading…</p>
    <template v-if="v">
      <h1>{{ v.title }}</h1>
      <p role="status">{{ v.text }}</p>
      <section v-if="v.hints.length" class="card">
        <h2>{{ v.check }}</h2>
        <ul class="setupHints"><li v-for="hint in v.hints" :key="hint">{{ hint }}</li></ul>
      </section>
      <section v-if="flow.correct" class="card" @input="flow.problem = ''">
        <template v-if="flow.correct.folder">
          <h2>Kept folders</h2>
          <UCheckbox v-model="flow.correct.keep" :disabled="flow.busy || flow.retry" :label="'Keep the data in ' + flow.correct.folder" />
        </template>
        <template v-else>
        <h2>Health check</h2>
        <p>Correct it here if it was wrong, then continue.</p>
        <label v-if="flow.correct.port !== undefined">Container port
          <UInput v-model="flow.correct.port" class="controlField" variant="none" inputmode="numeric" :disabled="flow.busy || flow.retry" />
        </label>
        <label>Health path
          <UInput v-model="flow.correct.healthPath" class="controlField" variant="none" autocomplete="off" :disabled="flow.busy || flow.retry" @keydown.enter.prevent="flow.needs || flow.choose('continue')" />
        </label>
        </template>
      </section>
      <form v-if="flow.needs" class="card" autocomplete="off" @submit.prevent="proceed" @input="flow.problem = ''">
        <h2>{{ flow.needs.variables.length || flow.needs.key || flow.needs.admin ? 'Enter these values again' : 'Confirm your password' }}</h2>
        <p v-if="flow.needs.variables.length || flow.needs.key || flow.needs.admin">Setup stopped before they were saved.</p>
        <template v-if="context.asked.length > 1">
          <EnvImport v-if="importing" :context="context" @pick="fill" @cancel="closeImport" />
          <UButton v-else ref="opener" class="btn smallbtn" variant="link" @click="importing = true">Import .env</UButton>
        </template>
        <label v-for="name in flow.needs.variables" :key="name">{{ name }}
          <UInput v-model="given.values[name]" type="password" autocomplete="new-password" class="controlField" variant="none" :required="!given.blank" />
        </label>
        <UCheckbox v-if="flow.needs.variables.some(name => !given.values[name])" v-model="given.blank" label="Save blank fields as empty values" />
        <label v-if="flow.needs.key">Existing application key
          <UInput v-model="given.key" type="password" autocomplete="new-password" class="controlField" variant="none" placeholder="base64:…" required />
        </label>
        <AdministratorPassword v-if="flow.needs.admin && !flow.retry" ref="admin" :disabled="flow.busy" />
        <template v-if="flow.needs.password">
          <template v-if="flow.needs.address">
            <p>Pinned address · {{ flow.needs.address }}</p>
            <p v-if="flow.needs.exposes" class="banner">{{ privateWarning }}</p>
          </template>
          <p v-else-if="flow.needs.again">The previous migration failed or its result is unknown. Check your database before trying again.</p>
          <p v-else>The database already has tables. Migrations can change or remove data.</p>
          <p v-if="flow.needs.partial">MySQL may keep partial table changes if a migration fails. Use the verified backup to recover.</p>
          <OperatorPassword v-if="!flow.retry" v-model="given.password" />
        </template>
        <p v-if="flow.problem" class="red" role="alert">{{ flow.problem }}</p>
        <div class="row wrap flowButtons">
          <UButton type="submit" class="primary" variant="link" :disabled="flow.busy">{{ flow.retry ? 'Retry same request' : 'Continue' }}</UButton>
          <UButton class="btn" variant="link" @click="flow.choose('overview')">Open site</UButton>
        </div>
      </form>
      <section v-if="v.steps.length" class="card flowSteps">
        <div class="flowTrack" role="progressbar" aria-label="Deployment progress" :aria-valuenow="v.done" :aria-valuemax="v.steps.length">
          <div :style="{ width: ((v.done + (v.kind === 'working' ? 0.4 : 0)) / v.steps.length) * 100 + '%' }"></div>
        </div>
        <ol aria-live="polite">
          <li v-for="step in v.steps" :key="step.id" :class="{ complete: step.state === 'done', current: step.state === 'running' }">
            <Icon :name="icons[step.state] || 'circle'" :class="{ spin: step.state === 'running', red: step.state === 'failed' }" :size="19" />
            {{ step.label }} <small>{{ step.note }}</small>
          </li>
        </ol>
        <details>
          <summary>Technical details</summary>
          <code>Job {{ v.job }}</code>
          <code v-if="v.code">Result {{ v.code }}</code>
        </details>
      </section>
      <CommandResults v-if="v.commands" class="card pad" :result="v.commands" @backup="go('Backups', { id: flow.site })" />
      <div v-if="v.actions.length && !flow.needs" class="row wrap flowButtons">
        <UButton v-for="(action, i) in v.actions" :key="action" :class="i ? 'btn' : 'primary'" variant="link" :disabled="flow.busy" @click="flow.choose(action)">
          {{ action === 'continue' && flow.retry ? 'Retry same request' : labels[action] }}
        </UButton>
      </div>
    </template>
    <p v-if="flow.problem && !flow.needs" class="red" role="alert">{{ flow.problem }}</p>
  </div>
</template>
<style scoped>
.setupHints { margin: 10px 0 0; padding-left: 20px; list-style: disc; }
.flowNarrow .setupHints li { display: list-item; padding: 5px 0; border: 0; }
</style>
