<script setup>
import { typeIndex } from '../../dashboard/data.js'
import PublishWarning from './PublishWarning.vue'
import FolderNotes from './FolderNotes.vue'
import PhpReview from '../../dashboard/PhpReview.vue'
import { phpPlan } from '../../dashboard/php.js'
import { validPhpReview } from '../phpSettings'
import { dockerRollback, interruption } from '../../dashboard/docker.js'
import { wordpressRollback } from '../../dashboard/wordpress.js'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { Failure, validID } from '../api'
import { utc } from '../presentation'
import { folderReview } from '../folders'
import { fileMessages } from '../fileMessages'
import { codeLabel, codeView, proxyRows, startRow, staticRows, validCode } from '../files'
import { filesGone } from '../../dashboard/project.js'
import { needs } from '../update'
import { servingChanges, showValue } from '../../dashboard/runtime.js'

const { model } = defineProps({ model: { type: Object, required: true } })
defineEmits(['cancel'])
const plan = ref(null)
const typed = ref('')
const typedBlur = ref(false)
const password = ref('')
const acknowledged = ref(false)
const waiting = ref(false)
const error = ref('')
const uncertain = ref(false)
const controller = new AbortController()
// The server says what a rollback asks for.
const asks = computed(() => plan.value ? needs(plan.value.requires) : { domain: false, password: false })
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
  stale_plan: 'The plan changed. Close this dialog and review a fresh preview.',
  dispatch_paused: 'Dispatch is paused. Check pending jobs in the CLI before resuming.',
  dispatch_blocked: 'Dispatch is blocked. Run keelstead agent status on the server.',
  rule_health: 'A routing rule covers the health path of that release. Change the rule on Routing first.',
  invalid: 'This site cannot be rolled back now. Refresh and try again.'
}
const texts = { ...fileMessages, ...refusals }
const sentence = (code) => code === 'files_missing' ? filesGone(codeView(plan.value?.targetCode)) : Object.hasOwn(texts, code) && texts[code]
const blocked = computed(() => plan.value && !plan.value.eligible)
const folder = computed(() => plan.value
  ? folderReview(plan.value, Object.keys(typeIndex).find(key => typeIndex[key] === model.site.type) || '', 'rollback', !!model.site.staging)
  : { facts: [], warnings: [] })
const php = computed(() => phpPlan(plan.value?.php, model.site.ops?.php))
const facts = computed(() => {
  const p = plan.value
  return [
    ['Site', p.domain],
    ['Current', 'r' + p.currentRevision + ' · ' + utc(p.currentAt)],
    ['Current release', p.currentCode ? codeLabel(p.currentCode) : p.currentRelease],
    ['Restore', 'r' + p.targetRevision + ' · ' + utc(p.targetAt)],
    ['Target release', p.targetCode ? codeLabel(p.targetCode) : p.targetRelease], ...startRow(p, model.site.type === 3), ...staticRows(p), ...proxyRows(p),
    ...(p.keptFolders?.length ? [['Kept folders', p.keptFolders.join(', ')]] : []),
    ...folder.value.facts,
    // An older version starts with the limits that are saved now.
    ...(p.running && p.next ? servingChanges({ ...p.running, memory: p.next.memory, grace: p.next.grace }, { ...p.next, ranWith: p.ranWith }, true) : []),
    ...[['memory', 'Saved memory limit'], ['grace', 'Saved grace period']]
      .filter(([k]) => p.running?.[k] && p.next?.[k] && p.running[k] !== p.next[k])
      .map(([k, label]) => [label, showValue(k, p.running[k]) + ' → ' + showValue(k, p.next[k])]),
    ...(Array.isArray(p.changedVariables) && p.changedVariables.length
      ? [['Variables changed since then', p.changedVariables.join(', ')]] : []),
    // Nothing runs for a static site or a reverse proxy.
    ...([2, 4].includes(model.site.type) ? [] : [['Workers', p.workers.map(w => w.group + ' × ' + w.replicas).join(', ') || 'None'],
      ['Scheduler', p.scheduler ? 'Drain and restart' : 'Disabled']])
  ]
})
// What a rollback leaves as it is, for this type of site.
const stays = computed(() => model.site.type === 3 ? dockerRollback : model.site.wp ? wordpressRollback : '')
let key
let submitted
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
        expectedRevision: plan.value.currentRevision, ...(asks.value.domain && { typedDomain: typed.value }),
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
    const result = await model.send(model.action, model.site.id, controller.signal, preview ? {} : submitted, key)
    controller.signal.throwIfAborted()
    if (preview) {
      if (!result || result.domain !== model.site.name || !Array.isArray(result.workers) || !needs(result.requires) || [result.currentCode, result.targetCode].some(x => x && !validCode(x)) || result.php !== undefined && !validPhpReview(result.php)) throw new Failure()
      if (result.eligible && !/^[a-f0-9]{64}$/.test(result.planDigest)) throw new Failure()
      if (result.publish) model.title = 'Publish local service'
      plan.value = result
      if (blocked.value) error.value = sentence(result.refusal) || refusals.unavailable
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
      : sentence(e.code) || (e instanceof Failure ? e.message : refusals.unavailable)
  } finally {
    waiting.value = model.sending = false
  }
}
onMounted(() => void send())
onUnmounted(() => controller.abort())
</script>

<template>
  <form class="applicationFlow" @submit.prevent="send" autocomplete="off">
    <p v-if="!plan && waiting" role="status">Checking the previous release…</p>
    <template v-else-if="plan && !blocked">
      <p>Traffic will switch to the earlier release. The site keeps the variables it is using now. Changes saved for later stay pending. Database changes and uploads stay in place. Rolling back again can restore the failing release.{{ plan.targetCode ? ' Rollback rebuilds missing folders with the old file commands. It runs no data commands.' : model.site.container ? ' Rollback runs no commands.' : '' }}</p>
      <p v-if="stays">{{ stays }}</p>
      <p v-if="plan.interrupts" class="caution">{{ interruption }}</p>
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
      <UButton v-if="!blocked && plan" variant="link" color="neutral" class="primary" type="submit"
        :disabled="waiting || (plan && asks.domain && typed !== plan.domain) || (plan && !uncertain && (plan.publish && !acknowledged || asks.password && !password))">
        {{ waiting ? 'Working…' : uncertain ? 'Retry same request' : 'Confirm rollback' }}
      </UButton>
    </div>
  </form>
</template>
