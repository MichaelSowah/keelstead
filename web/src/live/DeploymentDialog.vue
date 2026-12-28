<script setup>
import RuntimeFields from './RuntimeFields.vue'
import PublishWarning from "./PublishWarning.vue"
import FolderNotes from './FolderNotes.vue'
import PhpReview from '../../dashboard/PhpReview.vue'
import { phpPlan } from '../../dashboard/php.js'
import { validPhpReview } from '../phpSettings'
import PlanCommands from './PlanCommands.vue'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { Failure, request, validID } from '../api'
import { readSources } from '../deployments'
import { readSettings } from '../console'
import { folderName, folderProblem, folderReview, upgradeCommand } from '../folders'
import { typeIndex } from '../../dashboard/data.js'
import { nextDaily } from '../presentation'
import { needs } from '../update'
import { siteMessages } from '../siteMessages'
import { errors } from './refusals.js'
import { codeLabel, validCode } from '../files'
import { retireText } from '../keptFiles'
import { folderCopy } from './folderCopy.js'
import { refusedAccess } from './image.js'
import { servingChoice, servingNow, servingRefusal } from './runtimeSettings.js'
import { servingChanges } from '../../dashboard/runtime.js'
import ServingFields from '../../dashboard/ServingFields.vue'
import ImageAccess from '../../dashboard/ImageAccess.vue'

const { model } = defineProps({ model: { type: Object, required: true } })
defineEmits(['cancel'])
const { action:verb, site, candidate } = model
const retiring = ['stage-retire', 'retire'].includes(verb)
const consent = ref(false)
const copying = verb === 'stage-copy-uploads'
// Files that were checked for production take the place of an image here.
const given = verb === 'stage-launch' ? model.files : null
const policy = verb.startsWith('stage-expire-')
const manual = verb === 'stage-expire-off'
// One form: its button reviews and submits, unless the server asks for more.
const single = ['worker-enable', 'worker-scale', 'scheduler-enable', 'memory', 'stage-memory', 'site-schedule', 'host-schedule'].includes(verb)
const files = ref('Empty directory')
const lifetime = ref('Manual')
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
const domainBlur = ref(false)
const sourceBlur = ref(false)
const domainMismatch = computed(() => domainBlur.value && domain.value !== '' && domain.value !== review.value?.domain)
const password = ref('')
const acknowledged = ref(false)
const uncertain = ref(false)
const origins = ref([])
const approved = ref('')
const sourcesReady = ref(false)
const different = computed(() => action === 'approve-repository' && approved.value &&
  value.value.trim() && value.value.trim() !== approved.value)
const value = ref(action === 'memory' ? site.memoryMiB : '')
const visibility = ref(stage || site.privatePreview ? 'local' : site.rev ? site.visibility : '')
const truncated = ref(false)
// A container release can choose its folder at launch, except where the
// active release or production already decides it.
const type = Object.keys(typeIndex).find(key => typeIndex[key] === site.type) || ''
const places = action === 'launch' && site.container && !given && (!stage || site.rev > 0)
const folder = ref('')
const saved = ref(null)
const folderLock = computed(() => !saved.value ? 'Could not read the folder. This release keeps the current one.'
  : !saved.value.ready ? 'Upgrade the saved data on the server to choose a folder: ' + upgradeCommand
    : !stage && site.rev ? 'Production keeps this folder. Change it on staging, then promote it.' : '')
const folderError = computed(() => places && !folderLock.value ? folderProblem(folder.value) : '')
// The same goes for the port and health path. A proxy has only the path.
const serves = action === 'launch'
// The first staging release has no choice here. It repeats production.
const serving = ref(stage && !site.rev ? {} : { ...model.serving })
const servingError = computed(() => servingChoice(serving.value).error)
const now = ref({ note: 'Reading the current settings…' })
// A private image that a saved login or two-factor login would open.
const locked = ref(null)
const choices = [{ label: 'Local only', value: 'local' }, { label: 'Public internet', value: 'public' }]
const controller = new AbortController()
const signal = controller.signal
let key, selection, submission
const stageName = ref(site.prepared?.domain || '')
const clone = ['stage-prepare', 'stage-create', 'stage-seed'].includes(action)
const runtime=model.runtime
const row=runtime?.row
const fields=ref({group:row?.group||'',replicas:row?.desired||1,drainSeconds:30,definitionId:'',queues:''})
const runtimeEdit=runtime && ['worker-scale','worker-enable','scheduler-enable'].includes(verb)
const timer = model.timer
// Saved commands run before a new version goes online. The list stays on screen
// while the server reviews another choice.
const omit = ref([])
const listed = ref(null)
const refusedCommands = ref('')
const migrating = computed(() => !!review.value?.commands?.some((x) => x.migration && x.include))
async function include(position, on) {
  const before = omit.value
  omit.value = on ? before.filter((n) => n !== position) : [...before, position]
  await again()
  if (!review.value && !signal.aborted) omit.value = before
}
async function again() {
  review.value = null
  key = submission = undefined
  password.value = ''
  await submit()
}
async function leaveOut() {
  if (refusedCommands.value === 'migration_needs_deployment') omit.value = [...new Set([...omit.value, 0])]
  else {
    try {
      const x = await request('environments/' + site.id + '/commands', signal)
      omit.value = [...(x.migration ? [0] : []), ...x.commands.map((_, i) => i + 1)]
    } catch (e) {
      if (!signal.aborted) { problem.value = 'Could not read the saved commands. Try again.'; model.failure(e) }
      return
    }
  }
  await again()
}
// A new schedule starts empty. A suggested time is easy to save by mistake
// after changing only the minutes.
const daily=ref(timer?.old?.daily || '')
const remote=ref(!!timer?.old?.offsite)
const archive = model.archive
const verifyOnly = archive && verb.endsWith('-verify')
// Only the server knows what a review asks for.
const asks = computed(() => review.value ? needs(review.value.requires) : null)
const editable = (timer && !timer.remove) || runtimeEdit || chooseOrigin || ['stage-prepare', 'launch', 'memory', 'approve-origin', 'approve-repository', 'activate'].includes(action)
const transferNote = 'The server sends the encrypted archive and an unencrypted metadata receipt to the configured destination. It reads both back to verify them. Local sets remain available if sending fails.'
const advice = {
  'copy-uploads':'Stop production in Keelstead before copying. It stays stopped until you start it again. Keelstead blocks managed writers. A host administrator can still change files directly. A detected change stops the copy. Database masking does not sanitize uploaded files.',
  'expire-off':'Keep this copy until you remove it. A change that fails or is cancelled also stops the previous timer.',
  root: 'Prepare the active staged release again with another folder. The current staging release keeps running. The new one also picks up saved settings that staging does not use yet. Next, choose Test in staging to switch to it.',
  'host-backup':'Includes all sites, retired data and inventory. If the full capture fails, separate site sets may still be saved.',
  'site-backup-offsite':'Includes this site’s database and uploads when configured.',
  'site-verify':'Check the size and checksum of the local ciphertext. This does not test a restore.',
  'host-verify':'Check the size and checksum of the local ciphertext. This does not test a restore.',
  'uploads-enable':'This cannot be undone. Deploy or restart to mount /uploads. Backups retain this data. Active and candidate containers share it, even when a candidate fails. Staging starts with separate, empty storage.',
  'worker-scale':'Only the replica count changes. Excess workers drain in parallel. A stuck drain still uses resources and prevents growth.',
  'worker-disable':'Drain all slots and remove the group. Recreating a custom command requires the CLI.',
  'scheduler-disable':'Drain the scheduler. Scheduled tasks will stop.',
  'worker-enable':'Runs as an unprivileged process with this site’s settings, database access and uploads. Future images must keep providing this command.',
  'scheduler-enable':'Check for external schedulers to avoid duplicate runs. One unprivileged scheduler starts after the workers with this site’s settings, database access and uploads. Future images must keep providing this command.',
  // The files of the site can still be on their way when the window opens.
  get retire() { return (model.replacing ? 'This removes the old copy first. If replacement fails, there will be no staging copy. ' : '') + retireText(model.source()) },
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
  restart: 'The site stays online. Keelstead starts a new copy from the server’s own image, applies saved settings and switches after its health check.'
}
const input = computed(() => {
  const f=fields.value
  if (timer) return timer.remove ? {} : {daily:daily.value,mode:remote.value?'offsite':'local'}
  if (archive) return archive.archiveId ? {archiveId:archive.archiveId} : verb==='host-backup' ? {mode:model.offsite?'offsite':'local'} : {}
  switch (action) {
    case 'worker-scale':return {group:f.group,replicas:Number(f.replicas)}
    case 'worker-disable':return {group:f.group}
    case 'worker-enable':return {group:f.group,replicas:Number(f.replicas),definitionId:f.definitionId,drainSeconds:Number(f.drainSeconds),...(f.definitionId==='laravel-queue-v1' && f.queues && {queues:f.queues})}
    case 'scheduler-enable':return {definitionId:f.definitionId,drainSeconds:Number(f.drainSeconds)}
    case 'stage-promote': return chooseOrigin ? { origin:value.value } : {}
    case 'stage-prepare': return { stageDomain: stageName.value.trim() }
    case 'stage-create': return { stageDomain: site.prepared.domain, baselineId: site.prepared.id }
    case 'stage-seed': return { stageDomain: site.prepared.domain, baselineId: site.prepared.id, policyId: site.prepared.policy }
    case 'activate': return { candidateId: candidate.id, visibility: visibility.value, ...(omit.value.length && { omit: omit.value }) }
    case 'discard': return { candidateId: candidate.id }
    case 'root': return { folder: model.folder || null }
    case 'copy-uploads': return model.path ? { path: model.path } : {}
    case 'launch': return given ? { preparedId: given.id, ...servingChoice(serving.value).values } : site.container ? { digest: value.value.trim(),
      ...(places && !folderLock.value && folder.value !== saved.value.active && { folder: folder.value || null }), ...servingChoice(serving.value).values }
      : { origin: value.value, ...servingChoice(serving.value).values }
    case 'approve-origin': return { origin: value.value.trim() }
    case 'approve-repository': return { repository: value.value.trim() }
    case 'memory': return { memoryMiB: Number(value.value) }
    default: return {}
  }
})
const invalidRuntime=computed(()=>{
  if (!runtimeEdit || review.value) return ''
  const v=input.value
  const valid=s=>/^[a-z0-9](?:[a-z0-9-]{0,30}[a-z0-9])?$/.test(s)
  if (verb.startsWith('worker-') && !valid(v.group)) return 'Group names use 1–32 lowercase letters, digits or internal hyphens.'
  if (v.queues && (v.queues.split(',').length>4 || !v.queues.split(',').every(valid))) return 'Use up to four valid queue names without spaces.'
  if (verb.endsWith('-enable') && !v.definitionId) return 'Choose a command.'
  if ('replicas' in v && (!Number.isInteger(v.replicas)||v.replicas<1||v.replicas>32))return 'Choose 1–32 replicas.'
  if ('drainSeconds' in v && (!Number.isInteger(v.drainSeconds)||v.drainSeconds<1||v.drainSeconds>60))return 'Choose a drain limit of 1–60 seconds.'
  return ''
})
const copied = computed(() => copying && model.path ? folderCopy(review.value?.copy, model.path) : null)
const placed = computed(() => review.value ? folderReview(review.value, type, verb, stage) : { facts: [], warnings: [] })
// Versions from files have the same image, so its digest cannot tell them apart.
const versions = (p, image) => validCode(p.targetCode) ? [['Current files', validCode(p.currentCode) && codeLabel(p.currentCode)], ['New files', codeLabel(p.targetCode)]] : [[image, p.release]]
// A promotion always says what PHP needs. Other changes only if there is news.
const php = computed(() => {
  const x = phpPlan(review.value?.php, site.ops?.php)
  return x && (promotion || x.changes.length || x.memory.over) ? x : null
})
const facts = computed(() => {
  const p = review.value
  if (timer) return [['Scope',timer.server?'Entire server':site.name],['Current',p.priorDaily ? p.priorDaily+' UTC · '+(p.priorOffsite?'Local + off-site':'Local'):'No schedule'],['After confirmation', timer.remove?'Disabled':selection.daily+' UTC · '+(selection.mode==='local'?'Local':'Local + off-site')],
    ...(timer.remove ? [] : [['Next daily run',nextDaily(selection.daily)]])]
  if (archive) return [['Scope',archive.server?'Entire server':site.name],['Archive',selection.archiveId],['Destination',verifyOnly || selection.mode==='local'?'Local':'Configured off-site collection']].filter(([,v])=>v)
  if (runtime) return [
    ['Environment',stage?'Staging':'Production'],
    ['Settings','r'+p.config],['Group',selection.group],['Active release',p.release],
    ['Command',p.command?.join(' ') || p.definitionId || (row?.drainSeconds?'Custom command':'')],
    ['Drain limit',p.drainSeconds && p.drainSeconds+' s'],
    ['Replicas',selection.group && ((p.currentReplicas||0)+' → '+(selection.replicas||0))],
    ['Workers',verb.startsWith('worker-') && (p.workers+' → '+(p.workers-(p.currentReplicas||0)+(selection.replicas||0)))],
    ['Scheduler',verb.startsWith('worker-') && (p.scheduler?'Enabled':'Disabled')],
    ['Draining',p.draining],['Target memory change',p.memoryDeltaMiB && p.memoryDeltaMiB+' MiB'],
    ['Free network addresses',p.headroom!=null && String(p.headroom)]
  ].filter(([,v])=>v)
  if (promotion) return [['Checked (UTC)', p.checkedAt], ['From staging', p.stageDomain + ' · r' + p.stageRevision],
    ['To production', site.name + ' · r' + p.revision], ['Visibility', p.visibility], ...versions(p, 'Release'),
    ['Runtime',p.runtime],['Upstream',p.origin],['Pinned address',p.address],...placed.value.facts,...servingChanges(p.running,p.next),['Schema',migrating.value?'The saved migration runs':'No pending migrations'],
    ['Only in staging',p.onlyStage?.join(', ')],['Only in production',p.onlyProduction?.join(', ')],['Production settings','r'+p.config], ['Memory',site.container ? p.memoryMiB+' MiB' : ''],
    ['Worker drain',site.container ? p.workers + ' workers · Scheduler ' + (p.scheduler ? 'enabled' : 'disabled') : '']].filter(([,v])=>v)
  if (copying || policy) return [['Production',p.stageDomain],['Private copy',p.domain],['Baseline',p.baselineId],['Staging revision','r'+p.revision],...(copying ? [['Production revision','r'+p.stageRevision],...(model.path ? copied.value.facts : [['Maximum','1 GiB · 10,000 entries · 30 minutes']])] : [['Retirement',manual?'Manual':verb.slice(13)+' days after acceptance'], ...(!manual && p.ifAcceptedNow ? [['If accepted now',new Date(p.ifAcceptedNow*1000).toISOString().replace('T',' ').replace('.000Z',' UTC')]] : []), ['Data','Retained until permanent removal']])]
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
    ['Pinned address', p.address], ...versions(p, 'Digest'), ...placed.value.facts, ...servingChanges(p.running, p.next), ...(p.next?.healthPath && p.running?.healthPath !== p.next.healthPath ? [] : [['Health path', p.next?.healthPath || p.healthPath]]),
    ['Settings revision', site.container ? String(p.config) : ''],
    ['Memory', site.container ? p.memoryMiB + ' MiB' + (action === 'memory' ? ' → ' + selection.memoryMiB + ' MiB' : '') : ''],
    ['Processes', site.container ? p.workers + ' workers · Scheduler ' + (p.scheduler ? 'enabled' : 'disabled') : '']
  ].filter(([,v]) => v)
})
const ready = computed(() => {
  if (busy.value || invalidRuntime.value || !review.value && (folderError.value || servingError.value)) return false
  const p = review.value
  if (promotion && !p && chooseOrigin && !value.value) return false
  if (promotion && p && !uncertain.value && (expired.value || (!checking.value && site.container && !schema.value))) return false
  if (checking.value && p) return true
  if (!p && ['approve-repository', 'launch'].includes(action) &&
      (!sourcesReady.value || different.value || !given && !value.value.trim() || (action === 'launch' && site.container && !approved.value))) return false
  if (!p) return action === 'activate' ? !!visibility.value : action !== 'launch' || !!given || !!value.value
  if (uncertain.value) return true
  if ((retiring || copying) && !consent.value || copied.value?.refusal) return false
  return (!asks.value.domain || domain.value === p.domain) &&
    (!p.publish || acknowledged.value) && (!asks.value.password || password.value.length > 0)
})
function edit() {
  if (review.value?.publish) model.title = 'Activate release'
  omit.value = []
  listed.value = null
  domainBlur.value = sourceBlur.value = false
  review.value = null
  domain.value = password.value = problem.value = ''
  acknowledged.value = false
  key = submission = undefined
}
async function submit() {
  if (!ready.value) return
  busy.value = true
  problem.value = refusedCommands.value = ''
  locked.value = null
  let sent = false
  let p = review.value
  try {
    if (!p) {
      selection = input.value
      const result = await model.send(verb, site.id, signal, selection)
      if ((timer?.server || archive?.server) && !validID(result?.serverId)) throw new Failure()
      if (result?.action !== verb || result.domain !== site.name || result.revision !== site.rev ||
          (clone && result.stageDomain !== selection.stageDomain) ||
          !/^[a-f0-9]{64}$/.test(result.planDigest) || !needs(result.requires) || typeof result.publish !== 'boolean' ||
          result.php !== undefined && !validPhpReview(result.php) ||
          candidate && result.candidateId !== candidate.id) throw new Failure(409, 'stale_plan')
      if (promotion && (!site.stage || result.stageDomain !== site.stage.name ||
          result.stageRevision !== site.stage.revision || !Number.isFinite(Date.parse(result.checkedAt)))) throw new Failure(409, 'stale_plan')
      const more = needs(result.requires)
      if (single && !more.domain && !more.password && !result.publish) p = result
      else review.value = result
      listed.value = result.commands?.length ? { commands: result.commands, approved: !!result.approved, retryMigration: !!result.retryMigration } : null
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
      if (!p) return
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
      ...((retiring || copying) && { consent:true }),
      ...(promotion && site.container && { schemaUnchanged:true }),
      ...(asks.value?.domain && { typedDomain: domain.value }),
      ...(p.publish && { publish: true }) }
    if (asks.value?.password && !uncertain.value) {
      const target = (archive?.server || timer?.server) ? p.serverId : site.id
      const verify = model.send('reauth', target, signal, { environmentId: target, operation: verb, planDigest: p.planDigest, password: password.value }, key)
      password.value = ''
      await verify
    }
    sent = true
    const result = await model.send(verb, site.id, signal, submission, key)
    if (!validID(result?.jobId)) throw new Failure()
    const processTarget = verb.startsWith('worker-') ? {group:selection.group, count:selection.replicas || 0}
      : verb.startsWith('scheduler-') ? {count:verb==='scheduler-enable' ? 1 : 0} : undefined
    if (['stage-create','stage-seed'].includes(verb)) model.nextReview = [
      ...(files.value==='Private copy' ? ['Uploads are still empty. Stop production before copying.'] : []),
      ...(lifetime.value!=='Manual' ? ['Retirement is still manual. Choose '+lifetime.value+' to enroll.'] : [])
    ].join(' ')
    if (given) model.dropFiles()
    model.accepted(result.jobId, undefined, processTarget)
  } catch (e) {
    if (signal.aborted) return
    if (sent) uncertain.value = !e.status || e.status >= 500 || e.status < 400
    if (e.code === 'reauth_required') uncertain.value = false
    if (uncertain.value) review.value = p
    else if (!review.value) key = submission = undefined
    if (action === 'activate' && !sent && ['migration_needs_deployment', 'commands_unapproved'].includes(e.code)) refusedCommands.value = e.code
    if (given && ['prepared_changed', 'files_missing', 'writable_missing'].includes(e.code)) model.dropFiles()
    if (model.access && action === 'launch') locked.value = refusedAccess(e, approved.value)
    problem.value = uncertain.value ? 'This may have been accepted. Retry safely with the same request or check Activity.'
      : servingRefusal(e) || (Object.hasOwn(siteMessages(verb), e.code) ? siteMessages(verb)[e.code] : errors[e.code]) || (e.status === 429 ? 'Please wait ' + e.delay + ' seconds before trying again.' : e.message || 'Check the site and try again.')
  } finally {
    busy.value = model.sending = false
  }
}
onMounted(async () => {
  if (model.promoting && chooseOrigin) { value.value = site.stage.upstream; return submit() }
  if (!editable) return submit()
  if (!chooseOrigin && !['launch', 'approve-repository'].includes(action)) return
  busy.value = true
  try {
    const [sources, settings] = await Promise.all([readSources(site.id, signal),
      serves ? readSettings(site.id, signal).catch(() => null) : null])
    signal.throwIfAborted()
    saved.value = settings?.folder || null
    now.value = stage && !site.rev ? { note: 'The first staging release repeats production, including its port and health path.' } : servingNow(settings)
    folder.value = saved.value?.active || ''
    approved.value = sources.repository
    // A staging copy of a site from files runs the PHP image of its production.
    if (action === 'approve-repository' && !approved.value && stage && model.production) value.value = (await readSources(model.production, signal)).repository || ''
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
    <div class="registrationDomain">{{ (archive?.server || timer?.server) ? 'Whole server' : stage ? 'Staging' : 'Production' }}<strong>{{ site.name }}</strong></div>
    <p v-if="policy && !manual" class="caution">Turning the dashboard off, resetting your password or revoking access stops the timer. A failed or cancelled change stops the previous timer too. Deployments and promotion keep the same deadline.</p>
    <p v-if="stage && !retiring">Private staging · {{ site.name }}. Changes here do not update production settings.</p>
    <p :class="{ caution: ['approve-repository', 'stop'].includes(action) }">{{ advice[action] }}</p>
    <p v-if="archive && !verifyOnly && (verb!=='host-backup' || model.offsite)" class="caution">{{ transferNote }} {{ verb==='host-backup' ? 'This includes any fallback sets.' : '' }}</p>
    <template v-if="timer">
      <p v-if="timer.remove">Disable the timer and keep its files, archives and any backup already running.</p>
      <template v-else>
        <p>Daily in UTC. Saving may start a missed backup immediately, even while dispatch is paused. Missed runs can also start when the server comes back online.</p>
        <template v-if="!review">
          <label>Daily time (UTC)<UInput type="time" v-model="daily" required class="controlField" />
            <small v-if="timer.old">Saved time {{ timer.old.daily }} UTC</small>
            <small v-if="daily">Next daily run {{ nextDaily(daily) }}</small>
          </label>
          <UCheckbox class="choice" v-model="remote" label="Also send to the configured off-site collection" />
        </template>
        <p v-if="remote" class="caution">{{ transferNote }} Each run follows the destination configured at that time.</p>
      </template>
      <p v-if="timer.old">Installed {{ timer.old.installed?'yes':'no' }} · Enabled {{ timer.old.enabled?'yes':'no' }} · Active {{ timer.old.active?'yes':'no' }}</p>
      <p v-if="timer.old?.lastFailed" class="caution">Last run failed. Check the backup service journal.</p>
      <p v-if="timer.old?.next">Next run {{ timer.old.next }}</p>
      <p v-if="timer.old?.last">Last attempt {{ timer.old.last }}</p>
    </template>
    <template v-if="!review && !listed">
      <RuntimeFields v-if="runtimeEdit" :verb="verb" :fields="fields" :runtime="runtime"/>
      <small v-if="invalidRuntime" role="status">{{ invalidRuntime }}</small>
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
      <dl v-if="given"><div><dt>Files</dt><dd>{{ given.name }}</dd></div></dl>
      <label v-else-if="action === 'launch' && site.container">Image digest
        <UInput v-model="value" variant="none" class="controlField" placeholder="sha256:…" :readonly="stage && !site.rev && !!site.sourceDigest" required />
      </label>
      <label v-if="places">Folder
        <UInput v-model="folder" variant="none" class="controlField" spellcheck="false" autocapitalize="none"
          :placeholder="folderName('', type)" :readonly="busy || !!folderLock" :aria-invalid="!!folderError || undefined" aria-describedby="folderNote" />
      </label>
      <small v-if="places" id="folderNote" :class="{ red: folderError }" aria-live="polite">{{ busy ? 'Reading the current folder…' : folderError || folderLock ||
          (type === 'php' ? 'Where files are served from, such as public.' : 'Where the application starts, such as web.') + ' Leave it empty for the image’s own folder.' }}</small>
      <small v-else-if="action === 'launch' && site.container && (!stage || !site.rev)">The first staging release repeats production, including its folder.</small>
      <label v-if="chooseOrigin || action === 'launch' && !site.container">Approved origin
        <USelect v-model="value" aria-label="Approved origin" class="ksSelect" :items="origins" placeholder="Choose origin" :ui="{content:'ksChoices'}" />
        <small v-if="truncated" role="status">Only the first 25 approved origins are shown. Use the CLI if yours is missing.</small>
      </label>
      <ServingFields v-if="serves" :disabled="busy || !now.active" :note="now.note" :proxy="!site.container" :active="now.active || {}" :changes="serving" @change="serving = $event" />
      <label v-if="action === 'activate'">Visibility
        <USelect v-model="visibility" :disabled="stage || site.privatePreview || site.rev > 0" aria-label="Visibility" class="ksSelect" :items="choices" placeholder="Choose visibility" :ui="{content:'ksChoices'}" />
        <small>{{ site.privatePreview ? 'Only you can open this private site.' : site.rev ? 'Keep the existing visibility.' : 'Local HTTPS requires a .test domain.' }}</small>
      </label>
      <label v-if="action === 'memory'">New limit in MiB
        <UInput v-model="value" class="controlField" variant="none" type="number" :min="site.type === 0 ? 256 : 128" max="65536" required />
      </label>
    </template>
    <template v-else-if="review">
      <dl :class="{ retirementFacts: retiring }"><div v-for="[k,v] in facts" :key="k"><dt>{{ k }}</dt><dd>{{ v }}</dd></div></dl>
      <PhpReview v-if="php" :facts="php" />
      <FolderNotes :notes="placed.warnings" />
      <p v-if="promotion && site.container">Production keeps its settings. Matching names may have different values. Staging-only settings could be required by this release.</p>
      <p v-if="copied?.note">{{ copied.note }}</p>
      <p v-if="copied?.refusal" class="red" role="alert">{{ copied.refusal }} <code v-if="copied.path">{{ copied.path }}</code></p>
      <UCheckbox class="choice" v-if="copying" v-model="consent" :disabled="uncertain" label="I agree to copy these files, which may include personal data, into staging" />
      <template v-if="retiring">
        <p v-if="review.continuing" class="caution">An earlier retirement stopped partway. Continue only after checking this environment ID.</p>
        <UCheckbox class="choice" v-model="consent" :disabled="uncertain" label="I understand this site will stop serving and its name can be reused" />
      </template>
      <p v-if="expired" role="alert">Checks expired. Close and run checks again.</p>
      <template v-if="promotion && !checking">
        <p class="caution">Keelstead will verify a production backup, drain workers and switch traffic. Production data, settings, uploads and scheduler ownership stay in production. Rollback changes the release only.</p>
        <UCheckbox class="choice" v-if="site.container" v-model="schema" :disabled="uncertain" :label="migrating ? 'I confirm that the saved migration makes every database change of this release' : 'I confirm the database schema is unchanged'" />
      </template>
      <PublishWarning v-if="!checking && review.publish" v-model="acknowledged" />
      <label v-if="asks.domain && !checking">Type {{ site.name }} to confirm
        <UInput v-model="domain" @blur="domainBlur = true" @input="domainBlur = false" variant="none" class="controlField" :readonly="uncertain" required
          :aria-invalid="domainMismatch || undefined" :aria-describedby="domainMismatch ? 'domain-mismatch' : undefined" />
      </label>
      <small v-if="domainMismatch" id="domain-mismatch" role="alert" class="red">The domain does not match. Type {{ review.domain }} exactly.</small>
      <label v-if="asks.password && !checking && !uncertain">Operator password
        <UInput v-model="password" type="password" variant="none" class="controlField" autocomplete="off" required />
      </label>
    </template>
    <PlanCommands v-if="listed" :review="listed" :choose="action === 'activate'" :promotion="promotion" :disabled="busy || uncertain" @include="include" />
    <div v-if="clone && action !== 'stage-prepare' && review">
      <h3>After creation</h3>
      <p>The new copy starts with empty uploads and manual retirement. Each change needs a separate review.</p>
      <label v-if="review.uploads">Uploads<USelect class="ksSelect" aria-label="Uploads after creation" :disabled="busy || uncertain" v-model="files" :items="['Empty directory','Private copy']" /></label>
      <label>Expiry<USelect class="ksSelect" aria-label="Expiry after creation" :disabled="busy || uncertain" v-model="lifetime" :items="['Manual','7 days','14 days','30 days']" /></label>
    </div>
    <ImageAccess v-if="locked" connected :info="locked" @action="(...args) => model.access.open(...args)" />
    <p v-if="problem" role="alert" :class="uncertain ? 'caution' : 'red'">{{ problem }}</p>
    <UButton v-if="refusedCommands && !busy" variant="link" color="neutral" class="btn" type="button" @click="leaveOut">
      {{ refusedCommands === 'migration_needs_deployment' ? 'Leave the migration out' : 'Continue without the commands' }}</UButton>
    </div>
    <div class="end">
      <UButton variant="link" color="neutral" class="btn" type="button" :disabled="model.sending" @click="$emit('cancel')">{{ uncertain ? 'Close' : 'Cancel' }}</UButton>
      <UButton v-if="review && editable && !promotion && !uncertain" variant="link" color="neutral" class="btn" type="button" :disabled="busy" @click="edit">Edit</UButton>
      <UButton variant="link" color="neutral" class="primary" type="submit" :disabled="!ready">
        {{ busy ? 'Checking…' : uncertain ? 'Retry same request' : review ? (checking ? 'Review promotion' : model.title) : (checking ? 'Run checks' : single ? model.title : 'Review') }}
      </UButton>
    </div>
  </form>
</template>
