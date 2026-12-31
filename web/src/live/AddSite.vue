<script setup>
// Drafts live only in this authenticated view. Leaving it discards all input,
// except the check of files that runs or is ready, with harmless values.
// Every type is created on the server, once its saved data is new enough.
import { computed, nextTick, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useDashboard } from '../../dashboard/context.js'
import { types, versions } from '../../dashboard/data.js'
import CreateSite from '../../dashboard/CreateSite.vue'
import SetupProgress from './SetupProgress.vue'
import { creates } from '../setup'
import { leftCheck } from './leftChecks'
import {
  databaseNameProblem,
  domainError,
  fillAgain,
  fromFiles,
  isWordPress,
  selectType,
  siteDraft,
  sourceName,
  sources,
  suppliedNames,
  validateDraft
} from '../../dashboard/siteDraft.js'

const { s, active, confirm, go, validDomain } = useDashboard()
const route = useRoute()
const router = useRouter()
const heading = ref(null)
const setup = s.setup
const problem = ref('')
const connected = computed(() => creates(flow.form))
// What the form of a site from files begins with.
const fromGit = () => ({ file: '', repository: '', branch: '', projectFolder: '', folders: [] })
const fromZip = () => ({ file: '', folders: [] })
const fileTypes = { 0: () => ({ ...fromGit(), version: '8.5' }), 1: fromZip, 2: () => ({ ...fromGit(), version: '' }), 5: fromZip, 6: fromGit }
const flow = reactive({
  page: 'new',
  form: siteDraft(''),
  expanded: {},
  error: computed({
    get: () => problem.value || (connected.value ? setup.problem : ''),
    set(text) {
      problem.value = text
      if (!text) setup.edited()
    }
  }),
  connected,
  mysql: computed(() => s.flow.mysql),
  project: null,
  image: computed(() => (connected.value ? setup.image : null)),
  busy: computed(() => connected.value && setup.busy),
  retry: computed(() => connected.value && setup.retry),
  commands: computed(() => (connected.value ? setup.commands : null)),
  commandsNote: computed(() => (connected.value ? setup.commandsNote : '')),
  nodeReady: computed(() => setup.nodeReady),
  nodeNote: computed(() => setup.nodeNote),
  staticReady: computed(() => setup.staticReady),
  staticNote: computed(() => setup.staticNote),
  pythonReady: computed(() => setup.pythonReady),
  pythonNote: computed(() => setup.pythonNote),
  goReady: computed(() => setup.goReady),
  goNote: computed(() => setup.goNote),
  arch: computed(() => setup.arch),
  wordpressReady: computed(() => setup.wordpressReady),
  wpLanguages: setup.wpLanguages,
  dockerReady: computed(() => setup.dockerReady),
  dockerNote: computed(() => setup.dockerNote),
  proxyReady: computed(() => setup.proxyReady),
  proxyNote: computed(() => setup.proxyNote),
  note: computed(() => setup.note),
  describeImage: setup.describe,
  // The service sees the name of the site only if that is sent on.
  checkUpstream: (upstream, health) => setup.upstream.check(upstream, health, {
    ...(flow.form.customPreserve && { keepHost: !!flow.form.preserve }), ...(!flow.form.private && !checkDomain(flow.form.domain.trim().toLowerCase()) && { domain: flow.form.domain.trim().toLowerCase() })
  }),
  locked: computed(() => (connected.value && setup.ready === false ? setup.command : '')),
  show,
  choose(name) {
    const before = flow.form.type
    if (!selectType(flow.form, name)) return
    const { type } = flow.form
    // The files of one type are of no use for another one.
    if (type !== before || !fileTypes[type]) dropProject()
    if (fileTypes[type] && !flow.project) {
      Object.assign(flow.form, fileTypes[type]())
      flow.project = setup.project(flow.form)
    }
    show('configure')
  },
  async submit({ password, prepared, ...given } = {}) {
    const wrong = validateDraft(flow.form, checkDomain)
    if (wrong) {
      if (wrong === databaseNameProblem(flow.form)) flow.expanded.advanced = true
      flow.error = wrong
    }
    else if (connected.value) {
      await setup.create(flow.form, password, prepared, given)
      // These files no longer fit the form. It asks for another check.
      if (prepared && ['prepared_changed', 'writable_missing', 'files_missing'].includes(setup.code)) flow.project?.expire(setup.code)
    }
    else show('summary')
  }
})
const f = flow.form
// Files need a newer inventory. The other sources do not. Presets that are
// not connected send nothing.
const filesNote = computed(() => setup.filesNote || (connected.value ? '' : flow.form.preset + ' · Not connected yet. Choose another preset.'))
watch(() => [flow.project, filesNote.value], ([project, note]) => {
  if (project) Object.assign(project, { locked: note, lockCommand: setup.filesCommand })
}, { immediate: true })
// The server keeps no ZIP for a form that is gone.
function dropProject() {
  flow.project?.discard()
  flow.project = null
  delete f.repository
}
const supplied = computed(() => suppliedNames(f))
const address = computed(() => (f.private ? f.previewAddress : f.domain))
const container = computed(() => ![2, 4].includes(f.type))
const kind = computed(() => types[f.type]?.[0])
const application = computed(() => (f.type === 0 && f.preset !== 'Generic PHP' ? f.preset : kind.value))

function checkDomain(domain) {
  return domainError(domain, validDomain, (name) => active.value.some((site) => site.name === name))
}
// Keep only step names in history. A reload or a new session has no draft.
const steps = {
  new: '#add-site',
  configure: '#add-site/configure',
  summary: '#add-site/summary',
  preview: '#add-site/preview'
}
function show(page) {
  const to = { hash: steps[page] }
  if (router.options.history.state.back === router.resolve(to).fullPath) return router.back()
  return router.push(to)
}
function syncStep(hash) {
  if (route.name !== 'sites' || !hash.startsWith('#add-site')) return
  if (hash.startsWith('#add-site/progress/')) return (flow.page = 'progress')
  let page = Object.keys(steps).find((key) => steps[key] === hash)
  if (!page || f.type == null) page = 'new'
  if (page === 'preview' && !f.private) page = 'summary'
  // Forward can revisit a review after the operator edited the form.
  // The form itself creates a connected site, so it has no draft summary.
  if ((page === 'summary' || page === 'preview') && (connected.value || isWordPress(f) || validateDraft(f, checkDomain))) page = 'configure'
  if (hash !== steps[page]) return router.replace({ hash: steps[page] })
  flow.error = ''
  flow.page = page
  nextTick(() => {
    window.scrollTo(0, 0)
    heading.value?.focus({ preventScroll: true })
  })
}
const left = !route.hash.startsWith('#add-site/progress/') && leftCheck('new')
if (left) {
  fillAgain(f, left.form)
  flow.project = setup.project(f)
  void flow.project.resume()
  if (route.hash === steps.new) void router.replace({ hash: steps.configure })
}
watch(() => route.hash, syncStep, { immediate: true })
watch(() => (connected.value && f.source === 'image' ? sourceName(f) : ''), (image) => setup.image.type(image), { immediate: true })
onUnmounted(() => {
  setup.image.type('')
  setup.upstream.stop()
  flow.project?.close()
})
// Show the field the server refused.
watch(() => setup.field, (field) => { if (field === 'databaseName') flow.expanded.advanced = true })
// Creating the site asks again when this could not get an address.
watch(() => flow.page === 'configure' && f.private && !f.previewAddress, (need, _, cleanup) => {
  if (!need) return
  const flight = new AbortController()
  cleanup(() => flight.abort())
  setup.reserve(f, flight.signal).catch(() => {})
}, { immediate: true })
// Once the site exists, Continue asks for anything it still needs.
watch(() => setup.registered, (registered) => {
  if (!registered) return
  dropProject()
  const mine = ['Port', 'Health', 'Root', 'Version', 'Preset', 'Folders', 'Commands', 'Kept', 'Start', 'Preserve', 'Spa'].map((name) => ['custom' + name, false])
  Object.assign(f, siteDraft(''), { choice: undefined, commandSet: undefined, savedFileCommands: undefined, ...Object.fromEntries(mine) })
})
function publish() {
  confirm(
    'Put site online?',
    'Choose the domain that will replace the temporary address. This updates the draft only.',
    'Review deployment',
    ({ Domain }) => {
      f.domain = Domain
      f.private = false
    },
    {
      facts: [['Temporary address', f.previewAddress]],
      fields: [['Domain']],
      values: { Domain: '' },
      validate(values) {
        values.Domain = values.Domain.trim().toLowerCase()
        return checkDomain(values.Domain)
      }
    }
  )
}
</script>

<template>
  <section ref="heading" tabindex="-1" class="guide addSiteDraft" aria-label="Add site">
    <CreateSite v-if="flow.page === 'new' || flow.page === 'configure'" :flow="flow">
      <template v-if="connected || fromFiles(f)" #notice>{{ f.private
        ? 'Only you can open it, while you are signed in to Keelstead.'
        : 'Keelstead checks the site privately before visitors can reach it.' }}</template>
    </CreateSite>
    <SetupProgress v-else-if="flow.page === 'progress'" />
    <div v-else-if="flow.page === 'preview'" class="flowNarrow">
      <UButton class="link backLink" variant="link" @click="show('summary')">
        <Icon name="arrow-left" /> Site summary
      </UButton>
      <div class="card flowVisit">
        <div class="row"><Icon name="lock-keyhole" />{{ address }}</div>
        <h1>{{ application }} site</h1>
        <p>Private preview · Only you</p>
        <small>This is a local layout preview. No application code has run.</small>
      </div>
    </div>
    <div v-else class="flowNarrow">
      <UButton class="link backLink" variant="link" @click="show('configure')">
        <Icon name="arrow-left" /> Edit settings
      </UButton>
      <div class="row flowTitle">
        <Icon :name="f.private ? 'lock-keyhole' : 'globe'" :size="22" />
        <h1>{{ f.private ? 'Private preview' : 'Review deployment' }}</h1>
      </div>
      <p>Local draft only. Nothing has been registered, deployed or published.</p>
      <section class="card flowSummary">
        <h2>{{ f.private ? 'Temporary address' : 'Domain' }}</h2>
        <strong class="flowDomain">{{ address }}</strong>
        <dl>
          <div>
            <dt>Access</dt>
            <dd>{{ f.private ? 'Only me for now' : 'Everyone' }}</dd>
          </div>
          <div>
            <dt>{{ sources[f.source] }}</dt>
            <dd>{{ sourceName(f) }}</dd>
          </div>
          <div v-if="f.source === 'git'">
            <dt>Branch</dt>
            <dd>{{ f.branch }}</dd>
          </div>
          <div>
            <dt>Application</dt>
            <dd>{{ application }}</dd>
          </div>
          <div v-if="versions[kind]">
            <dt>Runtime</dt>
            <dd>{{ kind }} {{ f.version }}</dd>
          </div>
          <div v-if="f.type === 0">
            <dt>Engine</dt>
            <dd>{{ f.engine }}</dd>
          </div>
          <div v-if="f.type !== 4">
            <dt>Folder</dt>
            <dd>{{ f.root }}</dd>
          </div>
          <div v-if="f.type === 2">
            <dt>SPA fallback</dt>
            <dd>{{ f.spa ? 'On' : 'Off' }}</dd>
          </div>
          <template v-if="isWordPress(f)">
            <div>
              <dt>Site title</dt>
              <dd>{{ f.wpTitle }}</dd>
            </div>
            <div>
              <dt>Administrator</dt>
              <dd>{{ f.wpAdmin }}</dd>
            </div>
            <div>
              <dt>Multisite</dt>
              <dd>{{ f.multi ? 'On' : 'Off' }}</dd>
            </div>
          </template>
          <template v-if="container">
            <div>
              <dt>Container port</dt>
              <dd>{{ f.port }}</dd>
            </div>
            <div>
              <dt>Health path</dt>
              <dd>{{ f.health }}</dd>
            </div>
            <div>
              <dt>Memory</dt>
              <dd>{{ f.memory }} MB</dd>
            </div>
            <div>
              <dt>Database</dt>
              <dd>{{ f.database ? (isWordPress(f) ? 'MySQL' : 'PostgreSQL') : 'None' }}</dd>
            </div>
            <div v-if="f.vars.length">
              <dt>Your variables</dt>
              <dd>{{ f.vars.map((v) => v.name).join(', ') }}</dd>
            </div>
          </template>
          <div>
            <dt>Backups</dt>
            <dd>{{ f.daily ? 'Daily at 02:00 UTC' : 'Off' }}</dd>
          </div>
        </dl>
        <details v-if="container && supplied.length">
          <summary>Supplied automatically ({{ supplied.length }})</summary>
          <p>{{ supplied.join(', ') }}</p>
        </details>
      </section>
      <div class="row wrap flowButtons" :class="{ privateActions: f.private }">
        <template v-if="f.private">
          <UButton variant="link" class="btn" @click="show('preview')"
            ><Icon name="arrow-up-right" />Open preview</UButton
          >
          <UButton variant="link" class="primary" @click="publish"><Icon name="globe" />Put online</UButton>
        </template>
        <UButton variant="link" class="btn" @click="go()">Back to sites</UButton>
      </div>
    </div>
  </section>
</template>

<style scoped>
.addSiteDraft:focus {
  outline: none;
}
.flowNarrow .flowSummary {
  position: static;
}
.flowSummary dt {
  flex-shrink: 0;
}
.flowSummary dd {
  min-width: 0;
}
@media (max-width: 520px) {
  .privateActions {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .privateActions button {
    justify-content: center;
    white-space: normal;
  }
  .privateActions button:last-child {
    grid-column: 1 / -1;
  }
}
</style>
