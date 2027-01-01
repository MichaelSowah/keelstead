<script setup>
import { computed, inject, ref, watch } from 'vue'
import SiteResult from '../../dashboard/SiteResult.vue'
import { useDashboard } from '../../dashboard/context.js'
import { readCandidate, readCI, readSources } from '../deployments'
import { utc } from '../presentation'
import { chosenFiles } from './staging.js'
import { filesText, releaseFolder } from '../folders'
import { typeIndex } from '../../dashboard/data.js'
import { denied } from '../../dashboard/team.js'
import { staticClosed } from '../../dashboard/staticSite.js'

const props = defineProps({ site: { type: Object, required: true }, overview: Boolean })
const { go, deploy, s } = useDashboard()
// A copy belongs to those who manage the site. Only an administrator approves a source.
const closed = computed(() => props.site.staging ? s.rights?.manage === false : !!s.rights?.readOnly)
const why = (is) => is ? denied : undefined
const failure = inject('deploymentFailure')
const openReview = inject('deploymentAction')
function review(action) {
  openReview(props.site, action, ['discard', 'activate'].includes(action) ? candidate.value : null)
}
const panel = ref('')
// The files of a site are checked first. That happens on Deploy update.
const still = computed(() => props.site.type === 2)
// A new copy of a static site waits with the files of production. Others can
// take their place.
const waiting = computed(() => still.value && props.site.staging && !props.site.rev && !!chosenFiles(props.site.stagingOf?.id))
const elsewhere = computed(() => still.value && !props.site.staging ? staticClosed(props.site) : !props.site.project && !still.value ? '' : !props.site.staging ? 'Choose Deploy above to check and deploy files.'
  : (props.site.rev || still.value) && !chosenFiles(props.site.stagingOf?.id) ? 'Open ' + props.site.stagingOf?.name + ', check the files with Deploy and choose Try in staging.' : '')
const noVersion = 'The first version of this site comes from keelstead site deploy in the terminal.'
const candidate = ref(null)
const state = ref('loading')
const detail = ref(null)
const error = ref('')
const steps = {
  pulling: 'Pulling', creating: 'Creating', starting: 'Starting', probing: 'Checking health',
  ready: 'Ready', removing: 'Removing', failed: 'Failed', discarded: 'Discarded', other: 'Unknown',
  none: 'No switch', switching: 'Switching', draining: 'Draining', complete: 'Complete'
}
const typeOf = site => Object.keys(typeIndex).find(key => typeIndex[key] === site.type) || ''
const kind = { image: 'Container image', static: 'Static snapshot', proxy: 'Proxy' }

watch(() => props.site, async (site, _, cleanup) => {
  panel.value = ''
  candidate.value = null
  state.value = 'loading'
  const controller = new AbortController()
  cleanup(() => controller.abort())
  try {
    const result = await readCandidate(site.id, controller.signal)
    if (controller.signal.aborted) return
    candidate.value = result.candidate
    state.value = 'loaded'
  } catch (e) {
    if (controller.signal.aborted) return
    state.value = 'failed'
    failure(e)
  }
}, { immediate: true })

// Keep the disclosure local to the expanded section. Never prefetch or cache pins.
watch(panel, async (section, _, cleanup) => {
  detail.value = null
  error.value = ''
  if (section !== 'sources' && section !== 'ci') return
  const controller = new AbortController()
  cleanup(() => controller.abort())
  try {
    const read = section === 'sources' ? readSources : readCI
    const result = await read(props.site.id, controller.signal)
    if (!controller.signal.aborted) detail.value = result
  } catch (e) {
    if (controller.signal.aborted) return
    error.value = e.status === 404 ? 'This site is no longer available.' : 'Could not load these details. Close and try again.'
    failure(e)
  }
}, { flush: 'sync' })

function toggle(section) {
  panel.value = panel.value === section ? '' : section
}
</script>

<template>
  <section v-if="!overview || candidate || state === 'failed'" class="card deploymentRead" aria-label="Deployment status">
    <div class="deploymentBar">
      <div class="deploymentSummary" aria-live="polite">
        <Icon name="layers" />
        <strong>Private candidate</strong>
        <span v-if="site.stagingOf">Staging</span>
        <span v-else-if="site.privateRecovery">Private recovery</span>
        <span v-if="state === 'loading'">Checking…</span>
        <span v-else-if="state === 'failed'" class="deploymentWarning">Could not check. Refresh to try again.</span>
        <template v-else-if="candidate">
          <span class="deploymentState">{{ steps[candidate.step] }}</span>
          <span>{{ candidate.runtime || kind[candidate.kind] }}</span>
        </template>
        <span v-else>None</span>
      </div>
      <UButton v-if="overview" variant="link" color="neutral" class="btn smallbtn" @click="go('Deployments', site)">
        View deployments <Icon name="arrow-right" />
      </UButton>
      <div v-else class="deploymentTools">
        <UButton v-if="candidate" variant="link" color="neutral" class="btn smallbtn"
          :aria-expanded="panel === 'candidate'" @click="toggle('candidate')">Candidate details</UButton>
        <UButton v-if="site.container || still" variant="link" color="neutral" class="btn smallbtn"
          :aria-expanded="panel === 'ci'" @click="toggle('ci')"><Icon name="history" /> CI history</UButton>
        <UButton v-if="site.type !== 2" variant="link" color="neutral" class="btn smallbtn"
          :disabled="s.rights?.readOnly" :title="why(s.rights?.readOnly)"
          :aria-expanded="panel === 'sources'" @click="toggle('sources')"><Icon name="shield-check" /> Approved sources</UButton>
      </div>
    </div>
    <div v-if="!overview && (!site.staging || site.stagingOf) && !site.privateRecovery && state === 'loaded'" class="runActions">
      <div class="deploymentTools">
        <template v-if="candidate">
          <UButton v-if="waiting" variant="link" color="neutral" class="primary" :disabled="closed" :title="why(closed)" @click="review('launch')">Use the checked files</UButton>
          <UButton v-if="candidate.step === 'ready' && !site.stopped" variant="link" color="neutral" class="primary" :disabled="closed" :title="why(closed)" @click="review('activate')">{{ site.staging ? 'Test in staging' : 'Activate release' }}</UButton>
          <UButton variant="link" color="neutral" class="btn" :disabled="closed" :title="why(closed)" @click="review('discard')">Discard candidate</UButton>
        </template>
        <template v-else>
          <UButton v-if="still && !site.staging" variant="link" color="neutral" class="primary" :disabled="closed || !!elsewhere || site.stopped || !site.rev" :title="why(closed) || elsewhere || (site.rev ? undefined : noVersion)" @click="deploy(site)">Deploy update</UButton>
          <UButton v-else-if="!site.stopped" variant="link" color="neutral" class="primary" :disabled="closed || !!elsewhere" :title="why(closed) || elsewhere || undefined" @click="review('launch')">{{ site.staging ? 'Update staging' : 'Deploy privately' }}</UButton>
          <UButton v-if="!still" variant="link" color="neutral" class="btn" :disabled="s.rights?.server === false" :title="why(s.rights?.server === false)" @click="review(site.container ? 'approve-repository' : 'approve-origin')">{{ site.container ? 'Approve repository' : 'Approve origin' }}</UButton>
        </template>
      </div>
      <small v-if="still && !site.staging && !candidate && !site.rev">{{ noVersion }}</small>
      <div v-if="site.container || still && !staticClosed(site)" class="deploymentTools">
        <UButton v-if="!candidate && !still" variant="link" color="neutral" class="btn" :disabled="s.rights?.manage === false" :title="why(s.rights?.manage === false)" @click="review('memory')">Change memory</UButton>
        <template v-if="site.rev && !site.staging">
          <UButton v-if="!candidate && !site.stopped && !still" variant="link" color="neutral" class="btn" :disabled="closed" :title="why(closed)" @click="review('restart')">Restart site</UButton>
          <UButton variant="link" color="neutral" class="btn" :disabled="closed" :title="why(closed)" @click="review(site.stopped ? 'start' : 'stop')">{{ site.stopped ? 'Start site' : 'Stop site' }}</UButton>
        </template>
      </div>
    </div>
    <SiteResult v-if="!overview" place="Deployments" />
    <div v-if="panel" class="deploymentDetail">
      <template v-if="panel === 'candidate' && candidate">
        <h3>{{ kind[candidate.kind] }} · {{ candidate.step === 'ready' ? 'Private' : 'Requested' }}</h3>
        <span>Candidate ID</span> <code>{{ candidate.id }}</code>
        <span>Digest</span> <code>{{ candidate.digest }}</code>
        <span>Folder</span> <code>{{ releaseFolder(candidate.folder, candidate.files, typeOf(site)) }}</code>
        <template v-if="candidate.files"><span>Files served first</span> <code>{{ filesText(candidate.files) }}</code></template>
      </template>
      <p v-else-if="error" role="alert" class="deploymentWarning">{{ error }}</p>
      <p v-else-if="!detail" role="status">Loading…</p>
      <template v-else-if="panel === 'sources'">
        <h3>{{ site.container ? 'Approved repository' : 'Approved origins and pinned addresses' }}</h3>
        <code v-if="detail.repository">{{ detail.repository }}</code>
        <template v-else-if="detail.origins.length">
          <div v-for="pin in detail.origins" :key="pin.url" class="deploymentPin">
            <code>{{ pin.url }}</code><code>{{ pin.address }}</code>
          </div>
        </template>
        <p v-else>{{ site.container ? 'No approved repository.' : 'No approved origins.' }}</p>
        <p v-if="detail.truncated">Showing the first 25 origins.</p>
      </template>
      <template v-else>
        <h3>CI requests · latest 25</h3>
        <p v-if="!detail.items.length">No CI requests for this site.</p>
        <article v-for="(item, i) in detail.items" :key="i" class="deploymentAttempt">
          <div>
            <strong>{{ utc(item.startedAt) }}</strong>
            <span>{{ item.visibility === 'public' ? 'Public' : 'Private' }}</span>
            <span>Expected r{{ item.expectedRevision }}</span>
            <strong>{{ item.committedRevision ? 'Published r' + item.committedRevision : 'No published revision' }}</strong>
          </div>
          <div>
            <span :class="{ deploymentWarning: item.candidateStep === 'failed' }">Candidate · {{ steps[item.candidateStep] }}</span>
            <span :class="{ deploymentWarning: item.routeStep === 'failed' }">Traffic · {{ steps[item.routeStep] }}</span>
          </div>
          <p v-if="item.code === 'ci_skipped_commands'">This version came from CI. Commands did not run.</p>
          <code>{{ item.digest }}</code>
        </article>
      </template>
    </div>
  </section>
</template>
