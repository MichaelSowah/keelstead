<script setup>
import RuntimeFields from './RuntimeFields.vue'
import { rememberSetting, forgetSetting } from './runtime'
import PublishWarning from "./PublishWarning.vue"
import FolderNotes from './FolderNotes.vue'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { Failure, validID } from '../api'
import { readSources } from '../deployments'
import { readSettings } from '../console'
import { folderName, folderProblem, folderRefusals, folderReview, upgradeCommand } from '../folders'
import { typeIndex } from '../../dashboard/data.js'
import { nextDaily } from '../presentation'

const { model } = defineProps({ model: { type: Object, required: true } })
defineEmits(['cancel'])
const { action:verb, site, candidate } = model
const retiring = ['stage-retire', 'retire'].includes(verb)
const consent = ref(false)
const copying = verb === 'stage-copy-uploads'
const policy = verb.startsWith('stage-expire-')
const manual = verb === 'stage-expire-off'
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
// A container release can choose its folder at launch, except where the
// active release or production already decides it.
const type = Object.keys(typeIndex).find(key => typeIndex[key] === site.type) || ''
const places = action === 'launch' && site.container && (!stage || site.rev > 0)
const folder = ref('')
const saved = ref(null)
const folderLock = computed(() => !saved.value ? 'Could not read the folder. This release keeps the current one.'
  : !saved.value.ready ? 'Upgrade the saved data on the server to choose a folder: ' + upgradeCommand
    : !stage && site.rev ? 'Production keeps this folder. Change it on staging, then promote it.' : '')
const folderError = computed(() => places && !folderLock.value ? folderProblem(folder.value) : '')
const choices = [{ label: 'Local only', value: 'local' }, { label: 'Public internet', value: 'public' }]
const controller = new AbortController()
const signal = controller.signal
let key, selection, submission
const stageName = ref(site.prepared?.domain || '')
const clone = ['stage-prepare', 'stage-create', 'stage-seed'].includes(action)
const runtime=model.runtime
const row=runtime?.row
const setting=verb==='env-set'
const fields=ref({group:row?.group||'',name:row?.name||'',value:'',empty:false,kind:row && !row.secret?'setting':'secret',replicas:row?.desired||1,drainSeconds:30,definitionId:'',queues:''})
const database = verb==='database-create'
const runtimeEdit=runtime && ['database-create','worker-scale','worker-enable','scheduler-enable','env-set'].includes(verb)
const timer = model.timer
// A new schedule starts empty. A suggested time is easy to save by mistake
// after changing only the minutes.
const daily=ref(timer?.old?.daily || '')
const remote=ref(!!timer?.old?.offsite)
const archive = model.archive
const verifyOnly = archive && verb.endsWith('-verify')
const typed = timer ? true : archive ? !verifyOnly : !!runtime || promotion || retiring || stage || clone || ['approve-repository', 'approve-origin', 'stop', 'restart', 'activate'].includes(action)
const editable = (timer && !timer.remove) || runtimeEdit || chooseOrigin || ['stage-prepare', 'launch', 'memory', 'approve-origin', 'approve-repository', 'activate'].includes(action)
const apply='Restart or deploy to apply changes to the web app and processes. The current release stays on its saved settings. Changing settings may prevent rollback.'
const transferNote = 'The server sends the encrypted archive and an unencrypted metadata receipt to the configured destination. It reads both back to verify them. Local sets remain available if sending fails.'
const advice = {
  'copy-uploads':'Stop production in Keelstead before copying. It stays stopped until you start it again. Keelstead blocks managed writers. A host administrator can still change files directly. A detected change stops the copy. Database masking does not sanitize uploaded files.',
  'expire-off':'Keep this copy until you remove it. A change that fails or is cancelled also stops the previous timer.',
  root: 'Prepare the active staged release again with another folder. The current staging release keeps running. The new one also picks up saved settings that staging does not use yet. Next, choose Test in staging to switch to it.',
  'host-backup':'Includes all sites, retired data and inventory. If the full capture fails, separate site sets may still be saved.',
  'site-backup-offsite':'Includes this site’s database and uploads when configured.',
  'site-verify':'Check the size and checksum of the local ciphertext. This does not test a restore.',
  'host-verify':'Check the size and checksum of the local ciphertext. This does not test a restore.',
  'database-create':'Use a private socket with credentials supplied by Keelstead. Deploy or restart separately to apply the connection settings.',
  'env-set': 'The previous value cannot be read. '+apply,
  'env-unset': 'Remove this name from the next configuration. '+apply,
  'uploads-enable':'This cannot be undone. Deploy or restart to mount /uploads. Backups retain this data. Active and candidate containers share it, even when a candidate fails. Staging starts with separate, empty storage.',
  'worker-scale':'Only the replica count changes. Excess workers drain in parallel. A stuck drain still uses resources and prevents growth.',
  'worker-disable':'Drain all slots and remove the group. Recreating a custom command requires the CLI.',
  'scheduler-disable':'Drain the scheduler. Scheduled tasks will stop.',
  'worker-enable':'Runs as an unprivileged process with this site’s settings, database access and uploads. Future images must keep providing this command.',
  'scheduler-enable':'Check for external schedulers to avoid duplicate runs. One unprivileged scheduler starts after the workers with this site’s settings, database access and uploads. Future images must keep providing this command.',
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
  ...folderRefusals,
  database_exists:'This site already has a database or a different name reserved. Refresh the Database tab.',
  candidate_pending:'Activate or discard the private candidate before creating a database.',
  managed_setting:'This setting is managed or restricted in this environment.',
  setting_conflict:'Check the current names, variable type and settings limits. A secret cannot become a plain setting.',
  draft_expired:'This value expired. Edit the variable and re-enter it.',
  network_capacity:'The site network has too few free addresses. Redeploy a site on an old bridge before adding workers.',
  drain_pending:'A previous drain is still pending. Check Workers & Cron before enabling or disabling again. You can still reduce the worker count.',
  definition_missing:'The selected program is missing or cannot be executed in the active image.',
  image_unverified:'Could not verify the active image. Check the deployment.',
  php_missing:'PHP is missing from the executable search path.',
  artisan_missing:'The active image needs an artisan file in its working directory.',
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
  const f=fields.value
  if (timer) return timer.remove ? {} : {daily:daily.value,mode:remote.value?'offsite':'local'}
  if (archive) return archive.archiveId ? {archiveId:archive.archiveId} : verb==='host-backup' ? {mode:model.offsite?'offsite':'local'} : {}
  switch (action) {
    case 'database-create':return {name:runtime.reserved || f.name}
    case 'env-set':return {name:f.name,mode:row?'replace':'add',kind:f.kind,value:f.value}
    case 'env-unset':return {name:row.name}
    case 'worker-scale':return {group:f.group,replicas:Number(f.replicas)}
    case 'worker-disable':return {group:f.group}
    case 'worker-enable':return {group:f.group,replicas:Number(f.replicas),definitionId:f.definitionId,drainSeconds:Number(f.drainSeconds),...(f.definitionId==='laravel-queue-v1' && f.queues && {queues:f.queues})}
    case 'scheduler-enable':return {definitionId:f.definitionId,drainSeconds:Number(f.drainSeconds)}
    case 'stage-promote': return chooseOrigin ? { origin:value.value } : {}
    case 'stage-prepare': return { stageDomain: stageName.value.trim() }
    case 'stage-create': return { stageDomain: site.prepared.domain, baselineId: site.prepared.id }
    case 'stage-seed': return { stageDomain: site.prepared.domain, baselineId: site.prepared.id, policyId: site.prepared.policy }
    case 'activate': return { candidateId: candidate.id, visibility: visibility.value }
    case 'discard': return { candidateId: candidate.id }
    case 'root': return { folder: model.folder || null }
    case 'launch': return site.container ? { digest: value.value.trim(),
      ...(places && !folderLock.value && folder.value !== saved.value.active && { folder: folder.value || null }) } : { origin: value.value }
    case 'approve-origin': return { origin: value.value.trim() }
    case 'approve-repository': return { repository: value.value.trim() }
    case 'memory': return { memoryMiB: Number(value.value) }
    default: return {}
  }
})
const invalidRuntime=computed(()=>{
  if (!runtimeEdit || review.value) return ''
  const v=input.value
  if (database && !/^[a-z][a-z0-9_]{0,30}$/.test(v.name)) return 'Start with a lowercase letter. Use up to 31 lowercase letters, digits or underscores.'
  const valid=s=>/^[a-z0-9](?:[a-z0-9-]{0,30}[a-z0-9])?$/.test(s)
  if (setting) {
    if(!/^[A-Za-z_][A-Za-z0-9_]{0,127}$/.test(v.name)) return 'Use a variable name of up to 128 letters, digits or underscores. Start with a letter or underscore.'
    if (!v.value && !fields.value.empty) return 'Enter a replacement or confirm an empty value.'
    const bytes=new TextEncoder()
    if (bytes.encode(v.value).length>2048 || bytes.encode(JSON.stringify(v)).length>4096) return 'Value or encoded request is too large. Use the CLI.'
  }
  if (verb.startsWith('worker-') && !valid(v.group)) return 'Group names use 1–32 lowercase letters, digits or internal hyphens.'
  if (v.queues && (v.queues.split(',').length>4 || !v.queues.split(',').every(valid))) return 'Use up to four valid queue names without spaces.'
  if (verb.endsWith('-enable') && !v.definitionId) return 'Choose a command.'
  if ('replicas' in v && (!Number.isInteger(v.replicas)||v.replicas<1||v.replicas>32))return 'Choose 1–32 replicas.'
  if ('drainSeconds' in v && (!Number.isInteger(v.drainSeconds)||v.drainSeconds<1||v.drainSeconds>60))return 'Choose a drain limit of 1–60 seconds.'
  return ''
})
const placed = computed(() => review.value ? folderReview(review.value, type, verb, stage) : { facts: [], warnings: [] })
const facts = computed(() => {
  const p = review.value
  if (timer) return [['Scope',timer.server?'Entire server':site.name],['Current',p.priorDaily ? p.priorDaily+' UTC · '+(p.priorOffsite?'Local + off-site':'Local'):'No schedule'],['After confirmation', timer.remove?'Disabled':selection.daily+' UTC · '+(selection.mode==='local'?'Local':'Local + off-site')],
    ...(timer.remove ? [] : [['Next daily run',nextDaily(selection.daily)]])]
  if (archive) return [['Scope',archive.server?'Entire server':site.name],['Archive',selection.archiveId],['Destination',verifyOnly || selection.mode==='local'?'Local':'Configured off-site collection']].filter(([,v])=>v)
  if (database) return [['Environment ID',site.id],['Database',p.database],['Engine','PostgreSQL 16'],['Owner','Managed migration role'],['Action',p.continuing?'Continue existing setup':'Create private database']]
  if (runtime) return [
    ['Environment',stage?'Staging':'Production'],['Variable',selection.name],['Type',selection.kind],['Change',selection.mode],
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
    ['To production', site.name + ' · r' + p.revision], ['Visibility', p.visibility], ['Release',p.release],
    ['Runtime',p.runtime],['Upstream',p.origin],['Pinned address',p.address],...placed.value.facts,['Schema','No pending migrations'],
    ['Only in staging',p.onlyStage?.join(', ')],['Only in production',p.onlyProduction?.join(', ')],['Production settings','r'+p.config], ['Memory',site.container ? p.memoryMiB+' MiB' : ''],
    ['Worker drain',site.container ? p.workers + ' workers · Scheduler ' + (p.scheduler ? 'enabled' : 'disabled') : '']].filter(([,v])=>v)
  if (copying || policy) return [['Production',p.stageDomain],['Private copy',p.domain],['Baseline',p.baselineId],['Staging revision','r'+p.revision],...(copying ? [['Production revision','r'+p.stageRevision],['Maximum','1 GiB · 10,000 entries · 30 minutes']] : [['Retirement',manual?'Manual':verb.slice(13)+' days after acceptance'], ...(!manual && p.ifAcceptedNow ? [['If accepted now',new Date(p.ifAcceptedNow*1000).toISOString().replace('T',' ').replace('.000Z',' UTC')]] : []), ['Data','Retained until permanent removal']])]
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
    ['Pinned address', p.address], ['Digest', p.release], ...placed.value.facts, ['Health path', p.healthPath],
    ['Settings revision', site.container ? String(p.config) : ''],
    ['Memory', site.container ? p.memoryMiB + ' MiB' + (action === 'memory' ? ' → ' + selection.memoryMiB + ' MiB' : '') : ''],
    ['Processes', site.container ? p.workers + ' workers · Scheduler ' + (p.scheduler ? 'enabled' : 'disabled') : '']
  ].filter(([,v]) => v)
})
const ready = computed(() => {
  if (busy.value || invalidRuntime.value || !review.value && folderError.value) return false
  const p = review.value
  if (promotion && !p && chooseOrigin && !value.value) return false
  if (promotion && p && !uncertain.value && (expired.value || (!checking.value && site.container && !schema.value))) return false
  if (checking.value && p) return true
  if (!p && ['approve-repository', 'launch'].includes(action) &&
      (!sourcesReady.value || different.value || !value.value.trim() || (action === 'launch' && site.container && !approved.value))) return false
  if (!p) return action === 'activate' ? !!visibility.value : action !== 'launch' || !!value.value
  if (uncertain.value) return true
  if ((retiring || copying) && !consent.value) return false
  return (!typed || domain.value === p.domain) && (action !== 'approve-repository' || repository.value === p.repository) &&
    (!p.publish || acknowledged.value) && (!p.protected || password.value.length > 0)
})
let accepted = false
function discardDraft() {
  if (!accepted && setting && review.value?.draftId && !uncertain.value && !model.sending)
    model.send('env-set/cancel',site.id,new AbortController().signal,{draftId:review.value.draftId}).catch(()=>{})
}
function edit() {
  discardDraft()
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
      const pending = model.send(verb, site.id, signal, selection)
      if(setting){
        fields.value.value=''
        fields.value.empty=false
        selection={name:selection.name,kind:selection.kind,mode:selection.mode}
      }
      const result = await pending
      if(setting){
        if(!validID(result?.draftId)) throw new Failure()
        selection.draftId=result.draftId
      }
      if (timer && (!result?.protected || timer.server && !validID(result.serverId))) throw new Failure()
      if (archive && (result.protected!==!verifyOnly || (archive.server && !validID(result.serverId)))) throw new Failure()
      if(database && result?.database !== selection.name) throw new Failure()
      if(runtime && verb!=='worker-scale' && !result?.protected) throw new Failure()
      if (result?.action !== verb || result.domain !== site.name || result.revision !== site.rev ||
          ((retiring || copying || policy && !manual) && !result.protected) || (clone && result.stageDomain !== selection.stageDomain) || (action === 'stage-seed' && !result.protected) ||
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
      ...((retiring || copying) && { consent:true }),
      ...(promotion && site.container && { schemaUnchanged:true }),
      ...(typed && { typedDomain: domain.value }), ...(action === 'approve-repository' && { typedRepository: repository.value }),
      ...(p.publish && { publish: true }) }
    if (p.protected && !uncertain.value) {
      const target = (archive?.server || timer?.server) ? p.serverId : site.id
      const verify = model.send('reauth', target, signal, { environmentId: target, operation: verb, planDigest: p.planDigest, password: password.value }, key)
      password.value = ''
      await verify
    }
    if (setting) rememberSetting(site.id,key)
    sent = true
    const result = await model.send(verb, site.id, signal, submission, key)
    if (!validID(result?.jobId)) throw new Failure()
    accepted = true
    if (setting) forgetSetting(site.id,key)
    const processTarget = verb.startsWith('worker-') ? {group:selection.group, count:selection.replicas || 0}
      : verb.startsWith('scheduler-') ? {count:verb==='scheduler-enable' ? 1 : 0} : undefined
    if (['stage-create','stage-seed'].includes(verb)) model.nextReview = [
      ...(files.value==='Private copy' ? ['Uploads are still empty. Stop production before copying.'] : []),
      ...(lifetime.value!=='Manual' ? ['Retirement is still manual. Choose '+lifetime.value+' to enroll.'] : [])
    ].join(' ')
    model.accepted(result.jobId, undefined, processTarget)
  } catch (e) {
    if (signal.aborted) return
    if (sent) uncertain.value = !e.status || e.status >= 500 || e.status < 400
    if (setting && sent && !uncertain.value) forgetSetting(site.id,key)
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
    const [sources, settings] = await Promise.all([readSources(site.id, signal),
      places ? readSettings(site.id, signal).catch(() => null) : null])
    signal.throwIfAborted()
    saved.value = settings?.folder || null
    folder.value = saved.value?.active || ''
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
onUnmounted(() => { discardDraft(); fields.value.value=''; password.value = ''; controller.abort() })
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
    <template v-if="!review">
      <template v-if="database">
        <label>Database name<UInput class="controlField" variant="none" :model-value="runtime.reserved || fields.name" @update:model-value="fields.name=$event" :readonly="!!runtime.reserved" required /></label>
        <p>PostgreSQL 16 · Managed migration owner · Production only</p>
      </template>
      <RuntimeFields v-else-if="runtimeEdit" :verb="verb" :fields="fields" :runtime="runtime"/>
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
      <label v-if="action === 'launch' && site.container">Image digest
        <UInput v-model="value" variant="none" class="controlField" placeholder="sha256:…" :readonly="stage && !site.rev && !!site.sourceDigest" required />
      </label>
      <label v-if="places">Folder
        <UInput v-model="folder" variant="none" class="controlField" spellcheck="false" autocapitalize="none"
          :placeholder="folderName('', type)" :readonly="busy || !!folderLock" :aria-invalid="!!folderError || undefined" aria-describedby="folderNote" />
      </label>
      <small v-if="places" id="folderNote" :class="{ red: folderError }" aria-live="polite">{{ busy ? 'Reading the current folder…' : folderError || folderLock ||
          (type === 'php' ? 'Where files are served from, such as public.' : 'Where the application starts, such as web.') + ' Leave it empty for the image’s own folder.' }}</small>
      <small v-else-if="action === 'launch' && site.container">The first staging release repeats production, including its folder.</small>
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
      <FolderNotes :notes="placed.warnings" />
      <p v-if="promotion && site.container">Production keeps its settings. Matching names may have different values. Staging-only settings could be required by this release.</p>
      <UCheckbox class="choice" v-if="copying" v-model="consent" :disabled="uncertain" label="I agree to copy these files, which may include personal data, into staging" />
      <template v-if="retiring">
        <p v-if="review.continuing" class="caution">An earlier retirement stopped partway. Continue only after checking this environment ID.</p>
        <UCheckbox class="choice" v-model="consent" :disabled="uncertain" label="I understand this site will stop serving and its name can be reused" />
      </template>
      <p v-if="expired" role="alert">Checks expired. Close and run checks again.</p>
      <template v-if="promotion && !checking">
        <p class="caution">Keelstead will verify a production backup, drain workers and switch traffic. Production data, settings, uploads and scheduler ownership stay in production. Rollback changes the release only.</p>
        <UCheckbox class="choice" v-if="site.container" v-model="schema" :disabled="uncertain" label="I confirm the database schema is unchanged" />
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
    <div v-if="clone && action !== 'stage-prepare' && review">
      <h3>After creation</h3>
      <p>The new copy starts with empty uploads and manual retirement. Each change needs a separate review.</p>
      <label v-if="review.uploads">Uploads<USelect class="ksSelect" aria-label="Uploads after creation" :disabled="busy || uncertain" v-model="files" :items="['Empty directory','Private copy']" /></label>
      <label>Expiry<USelect class="ksSelect" aria-label="Expiry after creation" :disabled="busy || uncertain" v-model="lifetime" :items="['Manual','7 days','14 days','30 days']" /></label>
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
