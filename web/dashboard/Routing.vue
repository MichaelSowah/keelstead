<script setup>
import { computed, ref, watch, h, resolveComponent, nextTick } from 'vue'
import {
  copy,
  areas,
  choices,
  codes,
  headerTypes,
  problem,
  rowError,
  changes,
  routeMessage
} from './rules.js'
import ReloadNotice from './ReloadNotice.vue'
import TaskDialog from './TaskDialog.vue'
import CopyCommand from './CopyCommand.vue'
import OperatorFields from './OperatorFields.vue'
import { submitted } from './access.js'
const props = defineProps({ site: Object, model: Object, sample: Boolean })
const emit = defineEmits(['save', 'apply', 'load', 'version', 'domains', 'logs'])
const a = props.site,
  state = props.model
const active = computed(() => state.history[0])
const c = ref(copy(state.draft))
const dirty = computed(() => JSON.stringify(c.value) !== JSON.stringify(active.value.data))
const health = computed(() => state.managed?.healthPath || a.settings['Health path'])
const error = computed(() => problem(c.value, health.value))
const preview = computed(() => state.lines(c.value))
const diff = computed(() => changes(state.lines(active.value.data), preview.value))
const details = computed(() =>
  fields.value
    .flat()
    .map(([k, name]) => [k, name])
    .concat([
      ['rules', 'Routing rules'],
      ['headers', 'Headers']
    ])
    .filter(([k]) => JSON.stringify(c.value[k]) !== JSON.stringify(active.value.data[k]))
    .map(([k, name]) =>
      Array.isArray(c.value[k])
        ? name + ' changed'
        : name + ' · ' + (active.value.data[k] ?? 'No limit') + ' → ' + (c.value[k] ?? 'No limit')
    )
)
const panel = ref(1),
  work = ref(null),
  msg = ref(''),
  mode = ref('Caddyfile'),
  modal = ref('')
watch(
  () => state.refresh,
  () => {
    work.value = null
    c.value = copy(state.draft)
  }
)
watch(
  () => state.done,
  (done) => {
    if (done) modal.value = ''
  }
)
const icons = ['corner-up-right', 'replace', 'network']
const check = () => h(resolveComponent('Icon'), { name: 'check', size: 15 })
const selectUI = { content: 'ksChoices' }
const summary = computed(() => {
  const x = c.value,
    n = x.rules.length
  return [
    a.name + ' · ' + (x.https ? 'HTTPS only' : 'HTTP + HTTPS'),
    n + ' ' + (n === 1 ? 'rule' : 'rules'),
    (a.type === 2 ? 'Path proxies' : a.type === 4 ? (a.proxy?.follow ? 'Follows DNS' : 'Pinned origin') : 'Port ' + a.settings['HTTP port']) +
      ' · ' +
      x.version,
    x.headers.length + ' custom · ' + (x.ip ? 'Real IP on' : 'Real IP off'),
    x.compression + ' · ' + (x.limit === null ? 'No limit' : x.limit + ' MB'),
    (x.access ? x.format + ' · ' + x.keep + ' days' : 'Access logs off') +
      (x.errors ? ' · Errors on'+(state.errorLogs?' · '+x.errorKeep+' days':'') : ' · Errors off'),
    'Caddyfile and configuration history'
  ]
})
const fields = computed(() => {
  const x = c.value
  return [
    [
      ['https', 'Force HTTPS', 'toggle', 'Redirect HTTP traffic to HTTPS with a 308.'],
      ['redirect', 'Alias redirect code', codes, 'Preserves the original path and query string.'],
      ['index', 'Index file', 'text', 'Comes with static sites']
    ],
    [],
    [
      [
        'version',
        'Upstream HTTP version',
        a.type === 4 ? ['Automatic', 'HTTP/1.1', 'HTTP/1.1 + HTTP/2'] : ['Automatic', 'HTTP/1.1'],
        'Automatic negotiates the available protocol.'
      ],
      ['connect', 'Connection timeout', 's', 'Time to establish a connection.'],
      ['read', 'Read timeout', 's', 'Time between upstream reads. Set 0 for no limit.'],
      ['write', 'Write timeout', 's', 'Time between upstream writes. Set 0 for no limit.'],
      ['wait', 'Response header timeout', 's', 'Time until response headers arrive. Set 0 for no limit.'],
      ['stream', 'Streaming', ['Automatic', 'Immediate'], 'Immediate sends each write without delay.'],
      ...(x.stream === 'Immediate'
        ? []
        : [
            [
              'buffer',
              'Response buffer',
              ['Automatic', '32KB', '64KB', '128KB', '256KB'],
              'Use the default unless the upstream needs buffering.'
            ]
          ]),
      ['preserve','Preserve original Host','toggle','Send the requested hostname to the application.']
    ],
    [
      ['ip', 'Send X-Real-IP', 'toggle', 'Pass the client address determined by Caddy.'],
      ['forward', 'Send X-Forwarded-Server', 'toggle', 'Include the public server hostname.']
    ],
    [
      ['compression', 'Compression', ['Zstandard + gzip', 'gzip', 'Off'], 'Compress eligible responses.'],
      ['limit', 'Maximum request body', 'MB', 'Applies before application upload limits.'],
      [
        'cache',
        'Cache policy',
        ['Application default', 'No storage', 'Revalidate', 'Private · 5 minutes'],
        state.cachePolicy?'For everything except images, styles, scripts and fonts.':state.settingsNote||'Not connected yet'
      ]
    ],
    [
      ['access', 'Access logs', 'toggle', 'Record requests for this site.'],
      ...(x.access
        ? [
            [
              'format',
              'Access log format',
              ['JSON', 'Console'],
              'Choose structured records or readable text.'
            ],
            ['keep', 'Access log retention', 'days', 'At most 100 MB for each site.']
          ]
        : []),
      ['errors', 'Error logs', 'toggle',state.errorLogs?'Requests that Caddy could not answer.':state.settingsNote||'Not connected yet'],
      ...(state.errorLogs && x.errors?[['errorKeep','Error log retention','days','Keep error logs for 1 to 365 days.']]:[])
    ],
    []
  ]
})
function change(k, v) {
  c.value[k] = v
  if (k === 'stream' && v === 'Immediate') c.value.buffer = 'Automatic'
}
watch(
  c,
  () => {
    if (!error.value) emit('save', copy(c.value), state.number)
    msg.value = ''
  },
  { deep: true, flush: 'sync' }
)
function start(kind, i = -1) {
  const saved = c.value[kind][i]
  work.value = {
    kind,
    i,
    value: copy(
      saved ||
        (kind === 'rules'
          ? { type: 'Redirect', path: '', dest: '/', code: '308' }
          : { type: 'Response', name: '', value: '' })
    ),
    error: ''
  }
  nextTick(() => document.querySelector('.rEdit input')?.focus())
}
function setType(type) {
  const r = work.value.value
  if (work.value.kind === 'rules') {
    if (type === 'Redirect') r.code ??= '308'
  }
  r.type = type
}
function save() {
  const { kind, i, value } = work.value
  const v = copy(value)
  if (v.type !== 'Redirect') delete v.code
  const list = c.value[kind]
  const e = rowError(c.value, kind, i, v, health.value)
  if (e) {
    work.value.error = e
    return
  }
  const trial = copy(c.value)
  trial[kind].splice(i < 0 ? list.length : i, i < 0 ? 0 : 1, v)
  if (problem(trial, health.value)) {
    work.value.error = problem(trial, health.value)
    return
  }
  list.splice(i < 0 ? list.length : i, i < 0 ? 0 : 1, v)
  leave()
}
// The keyboard goes back to the button that opened the form.
function leave() {
  const { i } = work.value
  const table = document.querySelector('.rEdit')?.closest('.rTable')
  work.value = null
  msg.value = ''
  nextTick(() => (table?.querySelectorAll('.rRow')[i]?.querySelector('.rActions button') || table?.querySelector('.rAdd button'))?.focus())
}
function switchPanel(i, on) {
  if (work.value) {
    msg.value = 'Save or cancel the inline edit first.'
    document.querySelector('.rEdit')?.scrollIntoView({ block: 'center' })
    return
  }
  panel.value = on ? i : -1
}
function showAdvanced(tab = 'Caddyfile') {
  switchPanel(6, true)
  mode.value = tab
  if (!work.value)
    nextTick(() =>
      requestAnimationFrame(async () => {
        const p = document.querySelector('.rPanel:last-child')
        if (!p) return
        await Promise.allSettled(p.getAnimations({ subtree: true }).map((a) => a.finished))
        if (panel.value === 6) p.scrollIntoView({ block: 'start', behavior: 'instant' })
      })
    )
}
const ruleList = (i) => (i === 1 ? 'rules' : 'headers')
// In the console the name that a proxy sends is a change of its version, with
// the password. It is no part of the draft.
const hostApart = computed(() => typeof state.keepHost === 'boolean')
const notConnected = key => a.type===4 && (key==='preserve' ? !state.proxyHost && !hostApart.value : hostApart.value && fields.value[2].some(([k]) => k===key))
const sendsHost = 'Preserve original Host'
const nextHost = ref(false)
function changeHost(on) {
  nextHost.value = on
  modal.value = sendsHost
}
const locked = (i, key) => notConnected(key) || (i === 2 && key!=='preserve') || key==='index'||(key==='cache'&&!state.cachePolicy) || (key==='errors'&&!state.errorLogs) || state.busy
// A server lists its older versions without their documents.
function send(e) {
  if (modal.value === 'Discard draft?') replace(active.value.data)
  else if (modal.value === sendsHost) state.saveHost(nextHost.value, submitted(e).password)
  else emit('apply', state.number, submitted(e).password)
}
function older(h) {
  if (h.data) return replace(h.data)
  panel.value = 1
  emit('version', h.id)
}
function replace(doc) {
  c.value = copy(doc)
  modal.value = ''
  panel.value = 1
}
</script>
<template>
  <div class="routing">
    <div class="rSticky">
      <div class="rBar between wrap">
        <div class="row wrap">
          <h2>Routing</h2>
          <span class="badge" :class="{ warn: dirty }">
            <i class="dot"></i>
            {{ state.saving ? 'Saving…' : error ? 'Invalid draft' : state.number ? 'Saved · draft #' + state.number : 'Saved' }}
          </span>
        </div>
        <div class="row wrap">
          <UButton variant="link" color="neutral" class="link" v-if="dirty" :disabled="!!state.locked" @click="modal = 'Discard draft?'">
            Discard draft
          </UButton>
          <UButton class="rBtn" variant="outline" color="neutral" @click="showAdvanced()">
            <Icon name="code-xml" />
            Caddyfile
          </UButton>
          <UButton
            class="rBtn solid"
            :disabled="!dirty || !!error || !!work || state.saving || !!state.error || state.busy"
            @click="modal = 'Review changes'"
          >
            Review changes
            <Icon name="arrow-right" :size="15" />
          </UButton>
        </div>
      </div>
      <div class="banner" role="alert" v-if="msg || error">{{ msg || error }}</div>
    </div>
    <div v-if="state.error" class="banner" role="alert">
      {{ routeMessage(state.error, health) }}
      <UButton v-if="state.error.code === 'draft_changed'" variant="link" class="link" @click="emit('load')"
        >Load the newer draft</UButton
      >
      <UButton v-else-if="state.error.code === 'unsaved'" variant="link" class="link" @click="emit('save', copy(c), state.number)"
        >Save again</UButton
      >
      <span v-else-if="state.error.area"
        >{{ state.error.area }} · row {{ state.error.row + 1 }} · {{ state.error.field }}</span
      >
      <UButton
        v-if="['route_failed', 'other', 'stale_plan'].includes(state.error.code)"
        class="link"
        variant="link"
        @click="modal = 'Review changes'"
        >Retry</UButton
      >
    </div>
    <p v-if="state.locked" class="banner" role="status">{{ state.locked }}</p>
    <p v-if="state.done" role="status">{{ state.done }}</p>
    <div class="rStack">
      <template v-for="([title, icon], i) in areas" :key="title">
        <div v-if="i !== 2 || a.type === 4" class="rPanel card" :class="{ rOpen: panel === i }">
          <UCollapsible :open="panel === i" @update:open="(v) => switchPanel(i, v)">
            <UButton variant="link" color="neutral" class="rTitle" :aria-label="title">
              <span class="rIcon"><Icon :name="icon" :size="18" /></span>
              <strong>{{ title }}</strong>
              <span class="rSummary">{{ summary[i] }}</span>
              <Icon :name="panel === i ? 'chevron-up' : 'chevron-down'" :size="16" />
            </UButton>
            <template #content>
              <div class="rBody">
                <div class="rNote" v-if="i === 0">
                  <Icon name="lock" :size="15" />
                  Preferred domain · {{ a.name }}
                  <UButton variant="link" color="neutral" class="link" @click="emit('domains')">
                    Domains
                    <Icon name="arrow-right" :size="14" />
                  </UButton>
                </div>
                <div class="rNote" v-if="i === 2 && !hostApart">
                  <Icon name="lock" :size="15" />
                  Not connected yet
                </div>
                <div class="rNote" v-if="i === 3">
                  <Icon name="info" :size="15" />
                  Caddy sets X-Forwarded-For, X-Forwarded-Host and X-Forwarded-Proto.
                </div>
                <div class="rNote" v-if="i === 5">
                  <Icon name="scroll-text" :size="15" />
                  Review requests and application errors for this site.
                  <UButton variant="link" color="neutral" class="link" @click="emit('logs')">
                    View logs
                    <Icon name="arrow-right" :size="14" />
                  </UButton>
                </div>
                <fieldset class="rFields" :disabled="!!state.locked" v-if="fields[i].length">
                  <div class="rField" v-for="[key, name, options, help] in fields[i]" :key="key">
                    <div>
                      <strong>{{ name }}</strong>
                      <small>{{ notConnected(key)?'Not connected yet':help }}</small>
                    </div>
                    <div v-if="key === 'limit'" class="taskRow">
                      <UCheckbox
                        label="No limit"
                        :model-value="c.limit === null"
                        @update:model-value="c.limit = $event ? null : 64"
                      />
                      <input
                        v-if="c.limit !== null"
                        class="taskInput"
                        type="number"
                        aria-label="Maximum request body"
                        v-model.number="c.limit"
                        min="1"
                        max="4096"
                      />
                    </div>
                    <USwitch
                      :disabled="locked(i, key)"
                      v-else-if="options === 'toggle'"
                      class="rSwitch"
                      :aria-label="name"
                      :model-value="hostApart && key==='preserve' ? state.keepHost : c[key]"
                      @update:model-value="(v) => hostApart && key==='preserve' ? changeHost(v) : change(key, v)"
                    />
                    <USelect
                      v-else-if="Array.isArray(options)"
                      :disabled="locked(i, key)"
                      class="ksSelect"
                      :aria-label="name"
                      :items="options"
                      :model-value="c[key] ?? 'Redirect'"
                      :selected-icon="check"
                      :ui="selectUI"
                      @update:model-value="(v) => change(key, v)"
                    >
                      <template #trailing><Icon name="chevron-down" :size="15" /></template>
                    </USelect>
                    <UInput
                      v-else-if="options === 'text'"
                      disabled
                      class="ksInput"
                      :aria-label="name"
                      v-model="c[key]"
                    />
                    <UInput
                      v-else
                      class="ksInput"
                      :aria-label="name"
                      v-model.number="c[key]"
                      :disabled="locked(i, key)"
                      type="number"
                      :min="['read', 'write', 'wait'].includes(key) ? 0 : 1"
                    >
                      <template #trailing>
                        <span class="rUnit">{{ options }}</span>
                      </template>
                    </UInput>
                    <small class="red" v-if="options==='days' && (!Number.isInteger(c[key])||c[key]<1||c[key]>365)">Choose 1 to 365 days.</small>
                  </div>
                </fieldset>
                <template v-if="i === 1 || i === 3">
                  <fieldset class="rTable" :disabled="!!state.locked" v-for="kind in [ruleList(i)]">
                    <div class="rGrid rLegend">
                      <span>{{ i === 1 ? 'Rule type' : 'Direction' }}</span>
                      <span>{{ i === 1 ? 'Source path' : 'Header name' }}</span>
                      <span>{{ i === 1 ? 'Destination' : 'Value' }}</span>
                      <span></span>
                    </div>
                    <template v-for="(r, n) in [...c[kind], null]" :key="n">
                      <div v-if="r && (work?.kind !== kind || work.i !== n)" class="rGrid rRow">
                        <span class="row">
                          <Icon :name="i === 1 ? icons[choices.indexOf(r.type)] : 'braces'" :size="16" />
                          {{ r.type }}
                        </span>
                        <span class="rMono"
                          >{{ i === 1 ? r.path : r.name }}
                          <small v-if="r.path?.endsWith('/*')"
                            >Everything under this path goes to this one page.</small
                          >
                          <small class="red" v-if="state.error?.area === kind && state.error.row === n"
                            >{{ state.error.field }} · {{ routeMessage(state.error, health) }}</small
                          >
                        </span>
                        <span class="rValue">
                          {{ i === 1 ? r.dest : r.value }}
                          <i v-if="r.code">{{ r.code }}</i>
                        </span>
                        <div class="row rActions">
                          <UButton
                            variant="link"
                            color="neutral"
                            class="link"
                            :disabled="!!work"
                            :aria-label="'Edit ' + (r.path || r.name)"
                            @click="start(kind, n)"
                          >
                            <Icon name="pencil" :size="14" />
                            Edit
                          </UButton>
                          <UButton
                            variant="link"
                            color="neutral"
                            class="ic"
                            :disabled="!!work"
                            :aria-label="'Remove ' + (r.path || r.name)"
                            @click="c[kind].splice(n, 1)"
                          >
                            <Icon name="trash-2" :size="15" />
                          </UButton>
                        </div>
                      </div>
                      <form
                        v-if="work?.kind === kind && (work.i === n || (work.i === -1 && !r))"
                        class="rEdit"
                        @submit.prevent="save"
                        @keydown.esc="leave"
                      >
                        <div class="rGrid">
                          <USelect
                            class="ksSelect"
                            :aria-label="i === 1 ? 'Rule type' : 'Direction'"
                            :items="i === 1 ? choices : headerTypes"
                            :model-value="work.value.type"
                            :selected-icon="check"
                            :ui="selectUI"
                            @update:model-value="setType"
                          >
                            <template #trailing><Icon name="chevron-down" :size="15" /></template>
                          </USelect>
                          <UInput
                            v-if="i === 1"
                            class="ksInput"
                            aria-label="Source path"
                            v-model.trim="work.value.path"
                            placeholder="/old"
                            required
                          />
                          <UInput
                            v-else
                            class="ksInput"
                            aria-label="Header name"
                            v-model.trim="work.value.name"
                            placeholder="X-Application"
                            required
                          />
                          <div class="row">
                            <UInput
                              v-if="i === 1"
                              class="ksInput"
                              aria-label="Destination"
                              v-model.trim="work.value.dest"
                              placeholder="/new"
                              required
                            />
                            <UInput
                              v-else
                              class="ksInput"
                              aria-label="Header value"
                              v-model.trim="work.value.value"
                              required
                            />
                            <USelect
                              class="ksSelect rCode"
                              v-if="work.value.type === 'Redirect'"
                              aria-label="Redirect status"
                              :items="codes"
                              v-model="work.value.code"
                              :selected-icon="check"
                              :ui="selectUI"
                            >
                              <template #trailing><Icon name="chevron-down" :size="15" /></template>
                            </USelect>
                          </div>
                          <div class="row rActions">
                            <UButton
                              variant="link"
                              color="neutral"
                              type="button"
                              class="link"
                              @click="leave"
                            >
                              Cancel
                            </UButton>
                            <UButton type="submit" class="rBtn solid">Save</UButton>
                          </div>
                        </div>
                        <p v-if="work.value.path?.endsWith('/*')">
                          Everything under this path goes to this one page.
                        </p>
                        <p v-if="work.error" role="alert">{{ work.error }}</p>
                      </form>
                    </template>
                    <div class="between rAdd" v-if="!work">
                      <UButton
                        variant="link"
                        color="neutral"
                        class="link"
                        :disabled="c[kind].length >= (i === 1 ? 100 : 50)"
                        @click="start(kind)"
                      >
                        <Icon name="plus" :size="16" />
                        Add {{ i === 1 ? 'rule' : 'header' }}
                      </UButton>
                      <small>
                        {{
                          i === 1
                            ? 'Paths are relative to this site.'
                            : 'Forwarding headers stay under Keelstead control.'
                        }}
                      </small>
                    </div>
                  </fieldset>
                </template>
                <template v-if="i === 6">
                  <div class="taskRow">
                    <UButton
                      v-for="tab in ['Caddyfile', 'History']"
                      variant="link"
                      :class="mode === tab ? 'primary' : 'btn'"
                      @click="mode = tab"
                      >{{ tab }}</UButton
                    >
                  </div>
                  <div v-if="mode === 'History'">
                    <p class="taskHint taskGap">Domains and certificates do not come back.</p>
                    <div class="taskLine taskRow" v-for="h in state.history.slice(0, 50)" :key="h.id">
                      <strong>#{{ h.id }} · {{ h.label }}</strong
                      ><small>{{ h.when }}</small>
                      <UButton class="link" variant="link" :disabled="!!state.locked" @click="older(h)">Load as draft</UButton>
                    </div>
                  </div>
                  <CopyCommand v-else :command="preview.join('\n')" />
                </template></div></template
          ></UCollapsible></div
      ></template>
    </div>
    <TaskDialog
      v-if="modal"
      :title="modal"
      :busy="state.busy"
      :error="routeMessage(state.error, health)"
      :submit="modal === 'Discard draft?' ? 'Discard draft' : modal === sendsHost ? 'Save changes' : 'Apply'"
      @close="modal = ''; state.closeHost?.()"
      @submit="send"
    >
      <p v-if="modal === 'Discard draft?'">Return to active version #{{ active.id }}?</p>
      <template v-else-if="modal === sendsHost">
        <p>{{ nextHost ? 'The service gets the name that visitors open.' : 'The service gets its own name.' }}</p>
        <OperatorFields :sample="sample" />
      </template>
      <template v-else>
        <p v-for="text in details">{{ text }}</p>
        <pre
          class="taskReview"
        ><span v-for="line in diff" :class="line.startsWith('-')?'red':''">{{line+'\n'}}</span></pre>
        <p v-if="state.managed && !state.managed.online">These settings start when the site goes online.</p>
        <ReloadNotice v-else />
        <div v-if="state.loosens?.length" class="taskReview">
          <p>Looser · {{ state.loosens.join(', ') }}</p>
          <OperatorFields :sample="sample" />
        </div>
      </template>
    </TaskDialog>
  </div>
</template>
<style scoped>
.routing :deep(.command) {
  align-items: flex-start;
  min-width: 0;
}
.routing :deep(.command code),
pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  min-width: 0;
}
.routing fieldset {
  min-width: 0;
}
.rMono small {
  display: block;
  white-space: normal;
}
</style>
