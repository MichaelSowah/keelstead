<script setup>
import ApplicationTypes from '../../dashboard/ApplicationTypes.vue'
import { typeIndex } from '../../dashboard/data.js'
import PublishWarning from './PublishWarning.vue'
import FolderNotes from './FolderNotes.vue'
import PhpReview from '../../dashboard/PhpReview.vue'
import { phpPlan } from '../../dashboard/php.js'
import { validPhpReview } from '../phpSettings'
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { Failure, validID } from '../api'
import { types, utc } from '../presentation'
import { folderReview } from '../folders'
import { fileMessages } from '../fileMessages'
import { codeLabel, codeView, startRow, staticRows, validCode } from '../files'
import { filesGone } from '../../dashboard/project.js'
import { needs } from '../update'
import { servingChanges, showValue } from '../../dashboard/runtime.js'

const { model } = defineProps({ model: { type: Object, required: true } })
defineEmits(['cancel'])
const rollback = model.action === 'rollback'
const picking = ref(!rollback)
const form = reactive({ domain: '', type: 'php', port: 3000, healthPath: '/', spa: false })
const plan = ref(null)
const typed = ref('')
const typedBlur = ref(false)
const password = ref('')
const acknowledged = ref(false)
const waiting = ref(false)
const error = ref('')
const uncertain = ref(false)
const controller = new AbortController()
// Registration asks for nothing. The server says what a rollback asks for.
const asks = computed(() => rollback && plan.value ? needs(plan.value.requires) : { domain: false, password: false })
const spec = computed(() => plan.value?.application)
const refusals = {
  reauth_denied: 'Incorrect password. Please try again.',
  reauth_required: 'Confirm your password again.',
  port_reserved: 'A managed container uses the destination port.',
  port_range_overlap: 'The server’s temporary ports overlap the local service range.',
  stopped: 'Start this site before rolling back.',
  candidate_pending: 'Activate or discard the pending candidate before rolling back.',
  insufficient_storage: 'The disk of the server does not have enough room for the uploads that this version accepts. Free some space, then try again.',
  no_previous: 'No earlier distinct release is available.',
  unavailable: 'Check site status and service health on the server before trying again.',
  domain_taken: 'This domain is already in use. Choose another domain.',
  stale_plan: 'The plan changed. Close this dialog and review a fresh preview.',
  dispatch_paused: 'Dispatch is paused. Check pending jobs in the CLI before resuming.',
  dispatch_blocked: 'Dispatch is blocked. Run keelstead agent status on the server.',
  rule_health: 'A routing rule covers the health path of that release. Change the rule on Routing first.',
  invalid: 'Check the domain, application type and HTTP settings.'
}
const texts = { ...fileMessages, ...refusals }
const sentence = (code) => code === 'files_missing' ? filesGone(codeView(plan.value?.targetCode)) : Object.hasOwn(texts, code) && texts[code]
const blocked = computed(() => plan.value && (rollback ? !plan.value.eligible : !plan.value.available))
const folder = computed(() => rollback && plan.value
  ? folderReview(plan.value, Object.keys(typeIndex).find(key => typeIndex[key] === model.site.type) || '', 'rollback', !!model.site.staging)
  : { facts: [], warnings: [] })
const php = computed(() => rollback ? phpPlan(plan.value?.php, model.site.ops?.php) : null)
const facts = computed(() => {
  const p = plan.value
  if (rollback) return [
    ['Site', p.domain],
    ['Current', 'r' + p.currentRevision + ' · ' + utc(p.currentAt)],
    ['Current release', p.currentCode ? codeLabel(p.currentCode) : p.currentRelease],
    ['Restore', 'r' + p.targetRevision + ' · ' + utc(p.targetAt)],
    ['Target release', p.targetCode ? codeLabel(p.targetCode) : p.targetRelease], ...startRow(p), ...staticRows(p),
    ...folder.value.facts,
    // An older version starts with the limits that are saved now.
    ...(p.running && p.next ? servingChanges({ ...p.running, memory: p.next.memory, grace: p.next.grace }, { ...p.next, ranWith: p.ranWith }, true) : []),
    ...[['memory', 'Saved memory limit'], ['grace', 'Saved grace period']]
      .filter(([k]) => p.running?.[k] && p.next?.[k] && p.running[k] !== p.next[k])
      .map(([k, label]) => [label, showValue(k, p.running[k]) + ' → ' + showValue(k, p.next[k])]),
    ...(Array.isArray(p.changedVariables) && p.changedVariables.length
      ? [['Variables changed since then', p.changedVariables.join(', ')]] : []),
    // Nothing runs for a static site.
    ...(model.site?.type === 2 ? [] : [['Workers', p.workers.map(w => w.group + ' × ' + w.replicas).join(', ') || 'None'],
      ['Scheduler', p.scheduler ? 'Drain and restart' : 'Disabled']])
  ]
  const a = p.application
  return [
    ['Application', types[a.type]],
    ...(a.port ? [['Container port', a.port]] : []),
    ...(a.healthPath ? [['Health path', a.healthPath]] : [['SPA fallback', a.spa ? 'On' : 'Off']]),
    ['First deployment', p.bridge ? p.memoryMiB + ' MiB · private bridge · loopback port' : 'No application container']
  ]
})
let key
let submitted
function choose(index) {
  const type = Object.keys(typeIndex).find(key => typeIndex[key] === index)
  if (!type) return
  form.type = type
  picking.value = false
}
function edit() {
  plan.value = null
  error.value = ''
  key = submitted = undefined
}
function application() {
  const body = { domain: form.domain.trim(), type: form.type }
  if (form.type === 'static') return { ...body, spa: form.spa }
  if (form.type !== 'proxy') body.port = Number(form.port)
  return { ...body, healthPath: form.healthPath || '/' }
}
async function send() {
  if (waiting.value || blocked.value) return
  const preview = !plan.value
  if (!preview && asks.value.domain && typed.value !== plan.value.domain) return
  waiting.value = true
  error.value = ''
  let sent = false
  model.sending = !preview
  try {
    if (!preview && !key) {
      key = crypto.randomUUID()
      submitted = {
        ...(rollback ? { expectedRevision: plan.value.currentRevision, ...(asks.value.domain && { typedDomain: typed.value }) } : spec.value),
        ...(plan.value.publish && { publish: true }),
        planDigest: plan.value.planDigest
      }
    }
    if (!preview && plan.value.publish && !uncertain.value && !acknowledged.value) return
    if (!preview && asks.value.password && !uncertain.value) {
      if (!password.value) return
      const verify = model.send('reauth', model.site.id, controller.signal,
        { environmentId: model.site.id, operation: 'rollback', planDigest: plan.value.planDigest, password: password.value }, key)
      password.value = ''
      await verify
    }
    sent = !preview
    const result = await model.send(model.action, model.site?.id || '', controller.signal,
      preview ? (rollback ? {} : application()) : submitted, key)
    controller.signal.throwIfAborted()
    if (preview) {
      if (!result || (rollback ? result.domain !== model.site.name || !Array.isArray(result.workers) || !needs(result.requires) || [result.currentCode, result.targetCode].some(x => x && !validCode(x)) || result.php !== undefined && !validPhpReview(result.php)
        : !result.application || result.application.type !== form.type)) throw new Failure()
      if ((result.eligible || result.available) && !/^[a-f0-9]{64}$/.test(result.planDigest)) throw new Failure()
      if (result.publish) model.title = 'Publish local service'
      plan.value = result
      if (blocked.value) error.value = sentence(result.refusal || 'domain_taken') || refusals.unavailable
    } else {
      if (!validID(result?.jobId)) throw new Failure()
      model.accepted(result.jobId)
    }
  } catch (e) {
    if (controller.signal.aborted) return
    if (e.code === 'reauth_required') uncertain.value = false
    if (sent && (!e.status || e.status >= 500 || e.status < 400)) uncertain.value = true
    error.value = uncertain.value
      ? 'The server may have accepted this request. Retry with the same key, or check Activity before starting again.'
      : e.code === 'action_limit' ? 'Action limit reached. Try again in ' + e.delay + ' seconds.'
      : preview && !rollback && e.code === 'stale_plan' ? 'Registration requires inventory schema 27 or later. Upgrade in the CLI first.'
      : sentence(e.code) || (e instanceof Failure ? e.message : refusals.unavailable)
  } finally {
    waiting.value = model.sending = false
  }
}
onMounted(() => { if (rollback) void send() })
onUnmounted(() => controller.abort())
</script>

<template>
  <ApplicationTypes v-if="picking" live :selected="typeIndex[form.type]" @choose="choose" />
  <form v-else class="applicationFlow" @submit.prevent="send" autocomplete="off">
    <template v-if="!plan && !rollback">
      <div class="between">
        <strong>{{ types[form.type] }}</strong>
        <UButton variant="link" color="neutral" type="button" class="btn" :disabled="waiting" @click="picking = true">
          Change type
        </UButton>
      </div>
      <label>Domain
        <UInput variant="none" class="controlField" placeholder="app.example.com" v-model="form.domain" maxlength="254" required />
      </label>
      <small>No shell user is created. Automatic HTTPS starts at public activation.</small>
      <label v-if="form.type === 'static'">SPA fallback
        <USelect class="ksSelect" aria-label="SPA fallback" v-model="form.spa" :items="[{label:'Off',value:false},{label:'On',value:true}]" :ui="{ content: 'ksChoices' }" />
      </label>
      <div v-else class="httpFields">
        <label v-if="form.type !== 'proxy'">Container port
          <UInput class="controlField" variant="none" type="number" min="1" max="65535" v-model="form.port" required />
        </label>
        <label>Health path
          <UInput variant="none" class="controlField" v-model="form.healthPath" maxlength="1024" :required="form.type !== 'proxy'" placeholder="/" />
        </label>
      </div>
    </template>
    <p v-else-if="!plan && waiting" role="status">Checking the previous release…</p>
    <template v-else-if="plan && !blocked">
      <p v-if="rollback">Traffic will switch to the earlier release. The site keeps the variables it is using now. Changes saved for later stay pending. Database changes and uploads stay in place. Rolling back again can restore the failing release.{{ plan.targetCode ? ' Rollback rebuilds missing folders with the old file commands. It runs no data commands.' : model.site.container ? ' Rollback runs no commands.' : '' }}</p>
      <template v-else>
        <div class="registrationDomain">Check the domain<strong>{{ spec.domain }}</strong></div>
        <p>Registration creates a site at revision 0. Nothing is deployed and no database is created. Capacity is checked at deployment.</p>
      </template>
      <dl><div v-for="[label, value] in facts" :key="label"><dt>{{ label }}</dt><dd>{{ value }}</dd></div></dl>
      <PhpReview v-if="php" :facts="php" />
      <FolderNotes :notes="folder.warnings" />
      <template v-if="plan.publish">
        <strong>Public internet · {{ plan.origin }} · {{ plan.address }}</strong>
        <PublishWarning v-model="acknowledged" />
      </template>
      <label v-if="asks.password && !uncertain">Operator password
        <UInput v-model="password" type="password" class="controlField" variant="none" autocomplete="off" required />
      </label>
      <label v-if="asks.domain">Type {{ plan.domain }} to confirm
        <UInput variant="none" class="controlField" v-model="typed" :readonly="uncertain" required
          @blur="typedBlur = true" @input="typedBlur = false" />
        <small v-if="typedBlur && typed && typed !== plan.domain" role="alert" class="red">Type {{ plan.domain }} exactly.</small>
      </label>
    </template>
    <p v-if="error" role="alert" :class="uncertain ? 'caution' : 'red'">{{ error }}</p>
    <div class="end">
      <UButton variant="link" color="neutral" class="btn" type="button" :disabled="model.sending" @click="$emit('cancel')">{{ uncertain ? 'Close' : 'Cancel' }}</UButton>
      <UButton v-if="plan && !rollback && !uncertain" variant="link" color="neutral" class="btn" type="button" :disabled="waiting" @click="edit">Back</UButton>
      <UButton v-if="!blocked && (!rollback || plan)" variant="link" color="neutral" class="primary" type="submit"
        :disabled="waiting || (plan && asks.domain && typed !== plan.domain) || (plan && !uncertain && (plan.publish && !acknowledged || asks.password && !password))">
        {{ waiting ? 'Working…' : uncertain ? 'Retry same request' : !plan ? 'Review application' : rollback ? 'Confirm rollback' : 'Register application' }}
      </UButton>
    </div>
  </form>
</template>
