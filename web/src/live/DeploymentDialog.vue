<script setup>
import PublishWarning from "./PublishWarning.vue"
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { Failure, validID } from '../api'
import { readSources } from '../deployments'

const { model } = defineProps({ model: { type: Object, required: true } })
defineEmits(['cancel'])
const { action:verb, site, candidate } = model
const retiring = ['stage-retire', 'retire'].includes(verb)
const consent = ref(false)
const promotion = verb === 'stage-promote'
const checking = computed(() => promotion && !model.promoting)
const schema = ref(false)
const validUntil = ref(0)
const expired = ref(false)
let expiryTimer
const chooseOrigin = promotion && site.type === 4
const stage = !!site.staging
const action = stage ? verb.replace(/^stage-/, '') : verb
const busy = ref(false)
const problem = ref('')
const review = ref()
const domain = ref('')
const repository = ref('')
const domainBlur = ref(false)
const repositoryBlur = ref(false)
const sourceBlur = ref(false)
const domainMismatch = computed(() => domainBlur.value && domain.value !== '' && domain.value !== review.value?.domain)
const repositoryMismatch = computed(() => repositoryBlur.value && repository.value !== '' && repository.value !== review.value?.repository)
const password = ref('')
const acknowledged = ref(false)
const uncertain = ref(false)
const origins = ref([])
const approved = ref('')
const sourcesReady = ref(false)
const different = computed(() => action === 'approve-repository' && approved.value &&
  value.value.trim() && value.value.trim() !== approved.value)
const value = ref(action === 'memory' ? model.memoryMiB ?? site.memoryMiB : '')
const visibility = ref(stage ? 'local' : site.rev ? site.visibility : '')
const truncated = ref(false)
const choices = [{ label: 'Local only', value: 'local' }, { label: 'Public internet', value: 'public' }]
const controller = new AbortController()
const signal = controller.signal
let key, selection, submission
const stageName = ref(site.prepared?.domain || '')
const clone = ['stage-prepare', 'stage-create', 'stage-seed'].includes(action)
const typed = promotion || retiring || stage || clone || ['approve-repository', 'approve-origin', 'stop', 'restart', 'activate'].includes(action)
const editable = chooseOrigin || ['stage-prepare', 'launch', 'memory', 'approve-origin', 'approve-repository', 'activate'].includes(action)
const advice = {
  retire: (model.replacing ? 'This removes the old copy first. If replacement fails, there will be no staging copy. ' : '') +
    'Traffic will stop for this domain. The name can be reused. Files, databases, history and backups remain. External services keep running.',
  'stage-promote': 'Check the two live routes, staged release, migration history, isolation and production capacity. These checks do not move traffic.',
  'stage-prepare': 'Save the current release and settings as a baseline. This does not reserve the name or create a site.',
  'stage-create': 'Create a separate staging environment. No production credentials, scheduled tasks or uploads will be copied.',
  'stage-seed': 'Copy production database rows using the approved mask. Review the copy for sensitive data before deploying. Uploads stay empty.',
  'approve-repository': 'This repository is permanent for this site. To correct a mistake, delete the site using the CLI and register it again.',
  'approve-origin': 'Approve only this destination and pinned address. A changed pin can prevent rollback to an older release. The live route stays unchanged.',
  launch: site.container ? 'The private container can use this site’s database, uploads and credentials. Traffic stays on the current release.' : 'Keelstead will check the pinned upstream without moving traffic.',
  discard: 'Remove this private candidate. Traffic and release history stay unchanged.',
  activate: site.rev ? 'Traffic will move to this release. Keelstead drains workers and the scheduler before switching.' : 'The first activation adds this hostname and reloads Caddy. Connections may briefly drop.',
  memory: 'Save the desired limit. Restart or deploy separately to apply it.',
  stop: 'Visitors will receive HTTP 503. Workers and the scheduler will stop.',
  start: 'Start the same container and resume traffic after health checks. Pending settings stay pending.',
  restart: 'Registry access is required. Keelstead will pull the exact active image, apply pending settings and switch after readiness checks.'
}
const errors = {
  stage_candidate_pending: 'Staging has a private candidate. Activate it locally or discard it before running checks.',
  production_candidate_pending: 'Production has a private candidate. Activate or discard it before continuing.',
  site_stopped: 'A site is stopped. Start it before continuing.',
  deployment_required: 'An active release is required. Deploy and activate it before continuing.',
  settings_pending: 'Settings have not been applied. Restart or deploy the affected site before continuing.',
  production_changed: 'Production changed since this copy was made. Refresh staging and run checks again.',
  stage_attached: 'Remove the staging copy before retiring production.',
  schedule_active: 'Check the backup timer. Disable the site schedule and wait for any running backup to finish.',
  capacity: 'Insufficient capacity for this release.',
  checks_failed: 'The route, release or health check failed. Inspect both sites before trying again.',
  ledger_pending: 'Migration work is pending. Review the ledger and use the CLI for expansion.',
  same_release: 'Production already serves this release. A memory change alone cannot be promoted.',
  domain_taken: 'That domain is already in use. Choose another staging name.',
  invalid: 'Check the inputs and the exact site name.',
  stale_plan: 'The site or destination changed. Close this window and review it again.',
  review_hold: 'Resolve the review hold in Activity before trying again.',
  dispatch_paused: 'Job dispatch is paused.',
  dispatch_blocked: 'Job dispatch is blocked. Check agent status.',
  port_reserved: 'A managed container uses this port. Choose another service.',
  port_range_overlap: 'The server’s temporary port range overlaps the local service range.',
  repository_locked: 'Changing the repository would change which code this site can run. The current binding is permanent.',
  reauth_denied: 'Password incorrect. Enter your operator password again.',
  reauth_required: 'Confirm your password again to continue.'
}
const input = computed(() => {
  switch (action) {
    case 'stage-promote': return chooseOrigin ? { origin:value.value } : {}
    case 'stage-prepare': return { stageDomain: stageName.value.trim() }
    case 'stage-create': return { stageDomain: site.prepared.domain, baselineId: site.prepared.id }
    case 'stage-seed': return { stageDomain: site.prepared.domain, baselineId: site.prepared.id, policyId: site.prepared.policy }
    case 'activate': return { candidateId: candidate.id, visibility: visibility.value }
    case 'discard': return { candidateId: candidate.id }
    case 'launch': return site.container ? { digest: value.value.trim() } : { origin: value.value }
    case 'approve-origin': return { origin: value.value.trim() }
    case 'approve-repository': return { repository: value.value.trim() }
    case 'memory': return { memoryMiB: Number(value.value) }
    default: return {}
  }
})
const facts = computed(() => {
  const p = review.value
  if (promotion) return [['Checked (UTC)', p.checkedAt], ['From staging', p.stageDomain + ' · r' + p.stageRevision],
    ['To production', site.name + ' · r' + p.revision], ['Visibility', p.visibility], ['Release',p.release],
    ['Runtime',p.runtime],['Upstream',p.origin],['Pinned address',p.address],['Schema','No pending migrations'],
    ['Production settings','r'+p.config], ['Memory',site.container ? p.memoryMiB+' MiB' : ''],
    ['Worker drain',site.container ? p.workers + ' workers · Scheduler ' + (p.scheduler ? 'enabled' : 'disabled') : '']].filter(([,v])=>v)
  if (retiring) return [['Environment ID',site.id],
    ['Traffic',p.visibility === 'local' ? 'Local only' : p.visibility === 'public' ? 'Public internet' : 'Not published'],
    ['Revision','r'+p.revision],['Dependencies','No dependent stage'],['Site backup timer','Inactive']]
  if (clone) return [['Production', site.name + ' · r' + p.revision], ['Staging', p.stageDomain], ['Access', 'Local only'],
    ['Release', p.release], ['Database', p.database], ['Uploads', p.uploads ? 'Empty directory' : 'None'], ['Expiry', 'Manual']]
  if (action === 'approve-repository') return [['Repository', p.repository]]
  return [
    ['Environment', (stage ? 'Staging · r' : 'Production · r') + p.revision],
    ['Visibility', p.visibility === 'public' ? 'Public internet' : p.visibility === 'local' ? 'Local only' : 'Not published'],
    ['Candidate', p.candidateId], ['Repository', p.repository], ['Destination', p.origin], ['Previous pin', p.previousAddress],
    ['Pinned address', p.address], ['Digest', p.release], ['Health path', p.healthPath],
    ['Settings revision', site.container ? String(p.config) : ''],
    ['Memory', site.container ? p.memoryMiB + ' MiB' + (action === 'memory' ? ' → ' + selection.memoryMiB + ' MiB' : '') : ''],
    ['Processes', site.container ? p.workers + ' workers · Scheduler ' + (p.scheduler ? 'enabled' : 'disabled') : '']
  ].filter(([,v]) => v)
})
const ready = computed(() => {
  if (busy.value) return false
  const p = review.value
  if (promotion && !p && chooseOrigin && !value.value) return false
  if (promotion && p && !uncertain.value && (expired.value || (!checking.value && site.container && !schema.value))) return false
  if (checking.value && p) return true
  if (!p && ['approve-repository', 'launch'].includes(action) &&
      (!sourcesReady.value || different.value || !value.value.trim() || (action === 'launch' && site.container && !approved.value))) return false
  if (!p) return action === 'activate' ? !!visibility.value : action !== 'launch' || !!value.value
  if (uncertain.value) return true
  if (retiring && !consent.value) return false
  return (!typed || domain.value === p.domain) && (action !== 'approve-repository' || repository.value === p.repository) &&
    (!p.publish || acknowledged.value) && (!p.protected || password.value.length > 0)
})
function edit() {
  if (review.value?.publish) model.title = 'Activate release'
  domainBlur.value = repositoryBlur.value = sourceBlur.value = false
  review.value = null
  domain.value = repository.value = password.value = problem.value = ''
  acknowledged.value = false
  key = submission = undefined
}
async function submit() {
  if (!ready.value) return
  busy.value = true
  problem.value = ''
  let sent = false
  try {
    const p = review.value
    if (!p) {
      selection = input.value
      const result = await model.send(verb, site.id, signal, selection)
      if (result?.action !== verb || result.domain !== site.name || result.revision !== site.rev ||
          (retiring && !result.protected) || (clone && result.stageDomain !== selection.stageDomain) || (action === 'stage-seed' && !result.protected) ||
          !/^[a-f0-9]{64}$/.test(result.planDigest) || typeof result.protected !== 'boolean' ||
          typeof result.publish !== 'boolean' || (result.publish || action.startsWith('approve-')) && !result.protected ||
          candidate && result.candidateId !== candidate.id) throw new Failure(409, 'stale_plan')
      if (promotion && (!result.protected || !site.stage || result.stageDomain !== site.stage.name ||
          result.stageRevision !== site.stage.revision || !Number.isFinite(Date.parse(result.checkedAt)))) throw new Failure(409, 'stale_plan')
      review.value = result
      if (promotion) {
        if (model.promoting && result.planDigest !== model.checkedPlan) {
          site.stage.checks = false
          review.value = null
          throw new Failure(409, 'stale_plan')
        }
        site.stage.testing = false
        site.stage.checks = true
        site.stage.checkedAt = result.checkedAt
        site.stage.checkedPlan = result.planDigest
        site.stage.upstream = selection.origin
        validUntil.value = Date.now()+120000
        const current = site.stage
        clearTimeout(expiryTimer)
        expiryTimer = setTimeout(() => {
          if (current.checkedAt === result.checkedAt) current.checks = false
          expired.value = true
          password.value = ''
        }, 120000)
        model.title = model.promoting ? 'Promote release' : 'Ready to promote'
      }
      if (result.publish) model.title = 'Publish local service'
      return
    }
    if (checking.value) {
      model.promoting = true
      model.title = p.publish ? 'Publish local service' : 'Promote release'
      return
    }
    if (promotion && !uncertain.value && Date.now() >= validUntil.value) { expired.value = true; return }
    model.sending = true
    key ||= crypto.randomUUID()
    submission ||= { ...selection, expectedRevision: p.revision, planDigest: p.planDigest,
      ...(retiring && { consent:true }),
      ...(promotion && site.container && { schemaUnchanged:true }),
      ...(typed && { typedDomain: domain.value }), ...(action === 'approve-repository' && { typedRepository: repository.value }),
      ...(p.publish && { publish: true }) }
    if (p.protected && !uncertain.value) {
      const verify = model.send('reauth', site.id, signal, { environmentId: site.id, operation: verb, planDigest: p.planDigest, password: password.value }, key)
      password.value = ''
      await verify
    }
    sent = true
    const result = await model.send(verb, site.id, signal, submission, key)
    if (!validID(result?.jobId)) throw new Failure()
    model.accepted(result.jobId)
  } catch (e) {
    if (signal.aborted) return
    if (sent && (!e.status || e.status >= 500 || e.status < 400)) uncertain.value = true
    if (e.code === 'reauth_required') uncertain.value = false
    problem.value = uncertain.value ? 'This may have been accepted. Retry safely with the same request or check Activity.'
      : errors[e.code] || (e.status === 429 ? 'Please wait ' + e.delay + ' seconds before trying again.' : e.message || 'Check the site and try again.')
  } finally {
    busy.value = model.sending = false
  }
}
onMounted(async () => {
  if (model.promoting && chooseOrigin) { value.value = site.stage.upstream; return submit() }
  if (!editable || model.memoryMiB !== undefined) return submit()
  if (!chooseOrigin && !['launch', 'approve-repository'].includes(action)) return
  busy.value = true
  try {
    const sources = await readSources(site.id, signal)
    approved.value = sources.repository
    truncated.value = sources.truncated
    origins.value = sources.origins.map(o => o.url)
    sourcesReady.value = true
    if (action === 'launch') {
      if (stage && site.container && !site.rev) value.value = site.sourceDigest || ''
      if (site.container && !approved.value) problem.value = 'Approve a repository first.'
      if (!site.container && !origins.value.length) problem.value = 'Approve an origin first.'
    }
  } catch (e) { if (!signal.aborted) { problem.value = 'Could not read approved sources.'; model.failure(e) } }
  finally { busy.value = false }
})
onUnmounted(() => { password.value = ''; controller.abort() })
</script>

<template>
  <form class="applicationFlow deployFlow" @submit.prevent="submit" autocomplete="off">
    <div class="reviewBody">
    <div class="registrationDomain">{{ stage ? 'Staging' : 'Production' }}<strong>{{ site.name }}</strong></div>
    <p v-if="stage && !retiring">Private staging · {{ site.name }}. Changes here do not update production settings.</p>
    <p :class="{ caution: ['approve-repository', 'stop'].includes(action) }">{{ advice[action] }}</p>
    <template v-if="!review">
      <label v-if="action === 'stage-prepare'">Staging domain
        <UInput v-model="stageName" class="controlField" variant="none" required placeholder="preview.example.test" />
      </label>
      <dl v-if="approved">
        <div><dt>Approved repository</dt><dd>{{ approved }}</dd></div>
        <div v-if="different"><dt>Requested repository</dt><dd>{{ value.trim() }}</dd></div>
      </dl>
      <p v-if="different && sourceBlur" class="red" role="alert">{{ errors.repository_locked }}</p>
      <label v-if="action === 'approve-repository'">Image repository
        <UInput v-model="value" @blur="sourceBlur = true" @input="sourceBlur = false" variant="none" class="controlField" placeholder="ghcr.io/team/app" required />
      </label>
      <label v-if="action === 'approve-origin'">Origin URL
        <UInput v-model="value" variant="none" class="controlField" placeholder="https://app.example.org" required />
        <small>HTTPS on port 443 or http://127.0.0.1 on ports 10000–19999.</small>
      </label>
      <label v-if="action === 'launch' && site.container">Image digest
        <UInput v-model="value" variant="none" class="controlField" placeholder="sha256:…" :readonly="stage && !site.rev && !!site.sourceDigest" required />
      </label>
      <label v-if="chooseOrigin || action === 'launch' && !site.container">Approved origin
        <USelect v-model="value" aria-label="Approved origin" class="ksSelect" :items="origins" placeholder="Choose origin" :ui="{content:'ksChoices'}" />
        <small v-if="truncated" role="status">Only the first 25 approved origins are shown. Use the CLI if yours is missing.</small>
      </label>
      <label v-if="action === 'activate'">Visibility
        <USelect v-model="visibility" :disabled="stage || site.rev > 0" aria-label="Visibility" class="ksSelect" :items="choices" placeholder="Choose visibility" :ui="{content:'ksChoices'}" />
        <small>{{ site.rev ? 'Keep the existing visibility.' : 'Local HTTPS requires a .test domain.' }}</small>
      </label>
      <label v-if="action === 'memory'">New limit in MiB
        <UInput v-model="value" class="controlField" variant="none" type="number" :min="site.type === 0 ? 256 : 128" max="65536" required />
      </label>
    </template>
    <template v-else>
      <dl :class="{ retirementFacts: retiring }"><div v-for="[k,v] in facts" :key="k"><dt>{{ k }}</dt><dd>{{ v }}</dd></div></dl>
      <template v-if="retiring">
        <p v-if="review.continuing" class="caution">An earlier retirement stopped partway. Continue only after checking this environment ID.</p>
        <UCheckbox v-model="consent" :disabled="uncertain" label="I understand this site will stop serving and its name can be reused" />
      </template>
      <p v-if="expired" role="alert">Checks expired. Close and run checks again.</p>
      <template v-if="promotion && !checking">
        <p class="caution">Keelstead will verify a production backup, drain workers and switch traffic. Production data, settings, uploads and scheduler ownership stay in production. Rollback changes the release only.</p>
        <UCheckbox v-if="site.container" v-model="schema" :disabled="uncertain" label="I confirm the database schema is unchanged" />
      </template>
      <PublishWarning v-if="!checking && review.publish" v-model="acknowledged" />
      <label v-if="typed && !checking">Type {{ site.name }} to confirm
        <UInput v-model="domain" @blur="domainBlur = true" @input="domainBlur = false" variant="none" class="controlField" :readonly="uncertain" required
          :aria-invalid="domainMismatch || undefined" :aria-describedby="domainMismatch ? 'domain-mismatch' : undefined" />
      </label>
      <small v-if="domainMismatch" id="domain-mismatch" role="alert" class="red">The domain does not match. Type {{ review.domain }} exactly.</small>
      <label v-if="action === 'approve-repository'">Type the exact repository
        <UInput v-model="repository" @blur="repositoryBlur = true" @input="repositoryBlur = false" variant="none" class="controlField" :readonly="uncertain" required
          :aria-invalid="repositoryMismatch || undefined" :aria-describedby="repositoryMismatch ? 'repository-mismatch' : undefined" />
      </label>
      <small v-if="repositoryMismatch" id="repository-mismatch" role="alert" class="red">The repository does not match. Type {{ review.repository }} exactly.</small>
      <label v-if="review.protected && !checking && !uncertain">Operator password
        <UInput v-model="password" type="password" variant="none" class="controlField" autocomplete="off" required />
      </label>
    </template>
    <div v-if="clone">
      <p>Uploads · Empty directory where enabled</p>
      <UButton disabled title="Not connected yet" class="btn">Private copy</UButton>
      <p>Expiry · Manual</p>
      <UButton v-for="days in [7,14,30]" :key="days" disabled title="Not connected yet" class="btn">{{ days }} days</UButton>
      <small>Upload copying and automatic expiry · Not connected yet</small>
    </div>
    <p v-if="problem" role="alert" :class="uncertain ? 'caution' : 'red'">{{ problem }}</p>
    </div>
    <div class="end">
      <UButton variant="link" color="neutral" class="btn" type="button" :disabled="model.sending" @click="$emit('cancel')">{{ uncertain ? 'Close' : 'Cancel' }}</UButton>
      <UButton v-if="review && editable && !promotion && !uncertain" variant="link" color="neutral" class="btn" type="button" :disabled="busy" @click="edit">Edit</UButton>
      <UButton variant="link" color="neutral" class="primary" type="submit" :disabled="!ready">
        {{ busy ? 'Checking…' : uncertain ? 'Retry same request' : review ? (checking ? 'Review promotion' : model.title) : (checking ? 'Run checks' : 'Review') }}
      </UButton>
    </div>
  </form>
</template>
