<script setup>
import { computed, ref, watch, h, resolveComponent, nextTick } from 'vue'
import {
  copy,
  initialise,
  render,
  areas,
  choices,
  codes,
  headerTypes,
  origins,
  date,
  problem,
  rowError,
  changes
} from './rules.js'
const props = defineProps({ site: Object })
const emit = defineEmits(['change', 'domains', 'logs'])
const a = props.site
a.routing ??= initialise(a)
const state = a.routing
const active = computed(() => state.history[0])
const c = computed(() => state.draft)
const dirty = computed(() => JSON.stringify(c.value) !== JSON.stringify(active.value.data))
const aliases = computed(() => a.domains.map((d) => d.Domain))
const dirtyHosts = computed(() => !aliases.value.includes(c.value.primary))
const error = computed(() => (dirtyHosts.value ? 'Select a preferred domain in General.' : problem(c.value)))
const preview = computed(() => render(a, c.value))
const diff = computed(() => changes(a, active.value.data, c.value))
const panel = ref(1),
  work = ref(null),
  msg = ref(''),
  status = ref(''),
  mode = ref('Editor'),
  modal = ref(''),
  fail = ref(false),
  past = ref(null)
const icons = ['corner-up-right', 'replace', 'network']
const check = () => h(resolveComponent('Icon'), { name: 'check', size: 15 })
const selectUI = { content: 'ksChoices' }
const summary = computed(() => {
  const x = c.value,
    n = x.rules.length
  return [
    x.primary + ' · ' + (x.https ? 'HTTPS only' : 'HTTP + HTTPS'),
    n + ' ' + (n === 1 ? 'rule' : 'rules'),
    (a.type === 2 ? 'Path proxies' : a.type === 4 ? 'Pinned origin' : 'Port ' + a.settings['HTTP port']) +
      ' · ' +
      x.version,
    x.headers.length + ' custom · ' + (x.ip ? 'Real IP on' : 'Real IP off'),
    x.compression + ' · ' + x.limit + ' MB',
    (x.access ? x.format + ' · ' + x.keep + ' days' : 'Access logs off') +
      (x.errors ? ' · Errors on' : ' · Errors off'),
    'Caddyfile and configuration history'
  ]
})
const fields = computed(() => {
  const x = c.value
  return [
    [
      ['https', 'Force HTTPS', 'toggle', 'Redirect HTTP traffic to HTTPS with a 308.'],
      ['primary', 'Preferred domain', aliases.value, 'Manage hostnames and certificates in Domains & SSL.'],
      ...aliases.value
        .filter((d) => d !== x.primary)
        .map((d) => [
          'alias:' + d,
          d,
          ['Redirect', 'Serve site'],
          'Send visitors to the preferred domain or serve this site here.'
        ]),
      ...(aliases.value.some((d) => d !== x.primary && x['alias:' + d] !== 'Serve site')
        ? [['redirect', 'Alias redirect code', codes, 'Preserves the original path and query string.']]
        : []),
      ...(a.type === 2 ? [['index', 'Index file', 'text', 'Default file for directory requests.']] : [])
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
      ...(a.type === 4
        ? []
        : [['preserve', 'Preserve original Host', 'toggle', 'Send the requested hostname to the application.']])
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
        'Sets the Cache-Control response header.'
      ]
    ],
    [
      ['access', 'Access logs', 'toggle', 'Record requests for this site.'],
      ...(x.access
        ? [
            ['format', 'Access log format', ['JSON', 'Console'], 'Choose structured records or readable text.'],
            ['keep', 'Access log retention', 'days', 'Keep rotated logs for up to 365 days.']
          ]
        : []),
      ['errors', 'Error logs', 'toggle', 'Show errors for this site in the Keelstead log viewer.'],
      ...(x.errors
        ? [['errorKeep', 'Error retention', 'days', 'Site log policy only. System logs are managed separately.']]
        : [])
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
    status.value = ''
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
    if (type === 'Reverse proxy') r.dest = Object.keys(origins)[0]
    else if (r.type === 'Reverse proxy') r.dest = '/'
    if (type === 'Redirect') r.code ??= '308'
  }
  r.type = type
}
function save() {
  const { kind, i, value } = work.value
  const v = copy(value)
  if (v.type !== 'Redirect') delete v.code
  const list = c.value[kind]
  const e = rowError(c.value, kind, i, v)
  if (e) {
    work.value.error = e
    return
  }
  const trial = copy(c.value)
  trial[kind].splice(i < 0 ? list.length : i, i < 0 ? 0 : 1, v)
  if (kind === 'headers' && problem(trial)?.startsWith('Line')) {
    work.value.error = problem(trial)
    return
  }
  list.splice(i < 0 ? list.length : i, i < 0 ? 0 : 1, v)
  work.value = null
  msg.value = ''
}
function switchPanel(i, on) {
  if (work.value) {
    msg.value = 'Save or cancel the inline edit first.'
    document.querySelector('.rEdit')?.scrollIntoView({ block: 'center' })
    return
  }
  panel.value = on ? i : -1
}
function showAdvanced(tab = 'Editor') {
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
function validate() {
  status.value = error.value || 'Local checks passed. Review the generated configuration before applying.'
}
function review() {
  if (work.value || error.value || !dirty.value) return
  fail.value = false
  modal.value = 'Review changes'
}
function apply() {
  modal.value = ''
  if (fail.value) {
    msg.value =
      'Simulated reload failed. Configuration #' + active.value.id + ' is still active. The draft was kept.'
    return
  }
  const old = state.history.find((x) => JSON.stringify(x.data) === JSON.stringify(c.value))
  state.history.unshift({
    id: active.value.id + 1,
    data: copy(c.value),
    source: preview.value,
    when: date(),
    label: old ? 'Reverted to #' + old.id : 'Updated routing'
  })
  a.redirects = c.value.rules
    .filter((r) => r.type === 'Redirect')
    .map((r) => ({ Source: r.path, Destination: r.dest, Code: r.code }))
  if (a.type === 2) a.settings['Index file'] = c.value.index
  emit('change', 'Applied routing #' + active.value.id, a.name)
  msg.value = ''
}
function restore(h) {
  past.value = h
  if (dirty.value) {
    modal.value = 'Replace draft?'
    return
  }
  replace()
}
function replace() {
  state.draft = copy(past.value.data)
  modal.value = ''
  if (error.value) {
    msg.value = error.value
    return
  }
  review()
}
function discard() {
  state.draft = copy(active.value.data)
  work.value = null
  msg.value = ''
  modal.value = ''
}
const custom = ref(null)
watch(
  () => c.value.extra,
  () =>
    nextTick(() => {
      const box = document.querySelector('.rSource pre')
      const line = box?.querySelector('.inserted')
      if (box && line)
        box.scrollTop = line.getBoundingClientRect().top - box.getBoundingClientRect().top + box.scrollTop - 78
    })
)
function align(e) {
  if (custom.value) {
    custom.value.scrollTop = e.target.scrollTop
    custom.value.scrollLeft = e.target.scrollLeft
  }
}
function addSnippet(which) {
  const list = [
    'header X-Robots-Tag noindex',
    'request_header X-Application storefront',
    'header Permissions-Policy "camera=(), microphone=()"'
  ]
  c.value.extra = (c.value.extra.trimEnd() + '\n' + list[which]).trimStart()
}
const snippets = ['Discourage indexing', 'Identify application', 'Disable camera and microphone'].map(
  (label, i) => ({ label, onSelect: () => addSnippet(i) })
)
async function copyText(lines) {
  try {
    await navigator.clipboard.writeText(lines.join('\n'))
    status.value = 'Copied configuration.'
  } catch {
    status.value = 'Clipboard unavailable. Select the text to copy it.'
  }
}
const ruleList = (i) => (i === 1 ? 'rules' : 'headers')
function highlight(l) {
  return l.match(/^(\s*)(\S*)(.*)$/) || ['', '', '', '']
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
            {{ dirty ? 'Draft changes' : 'Active · #' + active.id }}
          </span>
        </div>
        <div class="row wrap">
          <UButton variant="link" color="neutral" class="link" v-if="dirty" @click="modal = 'Discard draft?'">
            Discard draft
          </UButton>
          <UButton class="rBtn" variant="outline" color="neutral" @click="showAdvanced()">
            <Icon name="code-xml" />
            Caddyfile
          </UButton>
          <UButton class="rBtn solid" :disabled="!dirty || !!error || !!work" @click="review">
            Review changes
            <Icon name="arrow-right" :size="15" />
          </UButton>
        </div>
      </div>
      <div class="banner" role="alert" v-if="msg || error">{{ msg || error }}</div>
    </div>
    <div class="rStack">
      <template v-for="([title, icon], i) in areas" :key="title">
        <div class="rPanel card" :class="{ rOpen: panel === i }">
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
                  Certificates and ACME validation are managed automatically.
                  <UButton variant="link" color="neutral" class="link" @click="emit('domains')">
                    Domains &amp; SSL
                    <Icon name="arrow-right" :size="14" />
                  </UButton>
                </div>
                <div class="rNote" v-if="i === 2">
                  <Icon name="lock" :size="15" />
                  {{
                    a.type === 2
                      ? 'These settings apply only to reverse proxy rules.'
                      : a.type === 4
                        ? 'Keelstead pins the upstream address, Host and TLS name.'
                        : 'The release controls the upstream port. WebSocket upgrades are automatic.'
                  }}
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
                <div class="rFields" v-if="fields[i].length">
                  <div class="rField" v-for="[key, name, options, help] in fields[i]" :key="key">
                    <div>
                      <strong>{{ name }}</strong>
                      <small>{{ help }}</small>
                    </div>
                    <USwitch
                      v-if="options === 'toggle'"
                      class="rSwitch"
                      :aria-label="name"
                      :model-value="c[key]"
                      @update:model-value="(v) => change(key, v)"
                    />
                    <USelect
                      v-else-if="Array.isArray(options)"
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
                    <UInput v-else-if="options === 'text'" class="ksInput" :aria-label="name" v-model="c[key]" />
                    <UInput
                      v-else
                      class="ksInput"
                      :aria-label="name"
                      v-model.number="c[key]"
                      type="number"
                      :min="['read', 'write', 'wait'].includes(key) ? 0 : 1"
                    >
                      <template #trailing>
                        <span class="rUnit">{{ options }}</span>
                      </template>
                    </UInput>
                  </div>
                </div>
                <template v-if="i === 1 || i === 3">
                  <div class="rTable" v-for="kind in [ruleList(i)]">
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
                        <span class="rMono">{{ i === 1 ? r.path : r.name }}</span>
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
                        @keydown.esc="
                          () => {
                            work = null
                            msg = ''
                          }
                        "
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
                            <USelect
                              v-if="work.value.type === 'Reverse proxy'"
                              class="ksSelect"
                              aria-label="Approved service"
                              :items="Object.keys(origins)"
                              v-model="work.value.dest"
                              :selected-icon="check"
                              :ui="selectUI"
                            >
                              <template #trailing><Icon name="chevron-down" :size="15" /></template>
                            </USelect>
                            <UInput
                              v-else-if="i === 1"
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
                              @click="
                                () => {
                                  work = null
                                  msg = ''
                                }
                              "
                            >
                              Cancel
                            </UButton>
                            <UButton type="submit" class="rBtn solid">Save</UButton>
                          </div>
                        </div>
                        <p v-if="work.error" role="alert">{{ work.error }}</p>
                      </form>
                    </template>
                    <div class="between rAdd" v-if="!work">
                      <UButton variant="link" color="neutral" class="link" @click="start(kind)">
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
                  </div>
                </template>
                <template v-if="i === 6">
                  <div class="between wrap editorTop">
                    <UTabs
                      v-model="mode"
                      class="rTabs"
                      :content="false"
                      :items="[
                        { label: 'Editor', value: 'Editor' },
                        { label: 'History', value: 'History' }
                      ]"
                    />
                    <div class="row wrap" v-if="mode === 'Editor'">
                      <UButton
                        variant="link"
                        color="neutral"
                        class="link"
                        :disabled="!!error"
                        @click="copyText(preview)"
                      >
                        <Icon name="copy" :size="15" />
                        Copy Caddyfile
                      </UButton>
                      <UButton class="rBtn" color="neutral" variant="outline" @click="validate">
                        <Icon name="circle-check" :size="16" />
                        Validate
                      </UButton>
                    </div>
                  </div>
                  <div v-if="mode === 'Editor'" class="rEditorWrap">
                    <div class="rEditors">
                      <div class="rCustom">
                        <div class="between">
                          <strong>Custom directives</strong>
                          <UDropdownMenu :items="snippets" :ui="{ content: 'ksMenu' }">
                            <UButton variant="link" color="neutral" class="link">
                              Insert snippet
                              <Icon name="chevron-down" :size="14" />
                            </UButton>
                          </UDropdownMenu>
                        </div>
                        <div class="rInputCode">
                          <pre
                            aria-hidden="true"
                            ref="custom"
                          ><span v-for="(l,n) in c.extra.split('\n')"><i>{{n+1}}</i><span :class="{comment:l.trim().startsWith('#')}">{{highlight(l)[1]}}<b>{{highlight(l)[2]}}</b>{{highlight(l)[3]}}</span>{{'\n'}}</span></pre>
                          <UTextarea
                            v-model="c.extra"
                            :rows="10"
                            :maxlength="4000"
                            spellcheck="false"
                            autocomplete="off"
                            autocorrect="off"
                            autocapitalize="off"
                            wrap="off"
                            class="rText"
                            aria-label="Custom directives"
                            @scroll.capture="align"
                            @keydown.meta.enter.prevent="validate"
                            @keydown.ctrl.enter.prevent="validate"
                          />
                        </div>
                        <p class="feedback" v-if="error || status" role="status" :class="{ bad: !!error }">
                          {{ error || status }}
                        </p>
                        <p>
                          Use
                          <b>header</b>
                          or
                          <b>request_header</b>
                          with custom X- headers. Response policies also support Referrer-Policy, Permissions-Policy
                          and Content-Language.
                        </p>
                        <p>Validation checks the preview rules locally. No live Caddy process runs here.</p>
                      </div>
                      <div class="rSource">
                        <div class="between">
                          <strong class="row">
                            <Icon name="lock" :size="14" />
                            Generated Caddyfile
                          </strong>
                          <small>{{ dirty ? 'Draft' : 'Active' }} · Read only</small>
                        </div>
                        <pre
                          tabindex="0"
                          aria-label="Generated Caddyfile"
                          class="rGenerated"
                        ><span v-for="(l,n) in preview" :class="{comment:l.trim().startsWith('#'),inserted:l.trim()&&c.extra.split('\n').some(x=>x.trim()===l.trim())}"><i>{{n+1}}</i>{{highlight(l)[1]}}<b>{{highlight(l)[2]}}</b>{{highlight(l)[3]}}</span></pre>
                      </div>
                    </div>
                    <div class="rNote">
                      <Icon name="lock" :size="15" />
                      Keelstead owns listeners, certificates, deployment targets and staging isolation. This preview
                      shows the site block with sample paths.
                    </div>
                  </div>
                  <div v-else>
                    <div class="rHistory between wrap" v-for="(h, n) in state.history">
                      <div class="row">
                        <span class="rIcon">#{{ h.id }}</span>
                        <div>
                          <strong>{{ h.label }}</strong>
                          <small>{{ h.when }}</small>
                        </div>
                      </div>
                      <div class="row">
                        <UButton
                          variant="link"
                          color="neutral"
                          class="link"
                          @click="
                            () => {
                              past = h
                              modal = 'Configuration #' + h.id
                            }
                          "
                        >
                          View
                        </UButton>
                        <UButton variant="link" color="neutral" v-if="n" class="btn" @click="restore(h)">
                          Revert
                        </UButton>
                        <span v-else class="badge">Active</span>
                      </div>
                    </div>
                  </div>
                </template>
              </div>
            </template>
          </UCollapsible>
        </div>
      </template>
    </div>
    <UModal
      :open="!!modal"
      @update:open="
        (v) => {
          if (!v) modal = ''
        }
      "
      :title="modal"
      :close="false"
      :transition="false"
      :ui="{ overlay: 'ksShade', content: 'ksModal wide' }"
    >
      <template #content>
        <div class="dialog rDialog">
          <div class="between">
            <h2>{{ modal }}</h2>
            <UButton variant="link" color="neutral" class="ic" aria-label="Close" @click="modal = ''">
              <Icon name="x" />
            </UButton>
          </div>
          <template v-if="modal === 'Review changes'">
            <p>{{ a.name }} · Active #{{ active.id }} → Draft</p>
            <pre
              class="rGenerated difference"
              tabindex="0"
            ><span v-for="l in diff" :class="l.startsWith('+')?'added':'removed'">{{l}}</span><span v-if="!diff.length">Only stored preferences changed.</span></pre>
            <p>
              A reload may interrupt connections opening on other sites. This simulation keeps the previous
              configuration if the reload fails.
            </p>
            <label class="row">
              <USwitch v-model="fail" class="rSwitch" aria-label="Simulate reload failure" />
              Simulate reload failure
            </label>
            <div class="end wrap">
              <UButton variant="link" color="neutral" class="btn" @click="modal = ''">Keep editing</UButton>
              <UButton class="rBtn solid" @click="apply">Apply changes</UButton>
            </div>
          </template>
          <template v-else-if="modal.startsWith('Configuration')">
            <pre
              class="rGenerated"
              tabindex="0"
            ><span v-for="(l,n) in past.source||render(a,past.data)"><i>{{n+1}}</i>{{l}}</span></pre>
            <div class="end">
              <UButton variant="link" color="neutral" class="btn" @click="modal = ''">Close</UButton>
              <UButton
                variant="link"
                color="neutral"
                class="primary"
                v-if="past.id !== active.id"
                @click="restore(past)"
              >
                Revert
              </UButton>
            </div>
          </template>
          <template v-else>
            <p>
              Unsaved routing changes will be lost. The active configuration stays in place until you apply a new
              one.
            </p>
            <div class="end">
              <UButton variant="link" color="neutral" class="btn" @click="modal = ''">Cancel</UButton>
              <UButton
                variant="link"
                color="neutral"
                class="primary danger"
                @click="modal === 'Discard draft?' ? discard() : replace()"
              >
                {{ modal === 'Discard draft?' ? 'Discard draft' : 'Replace draft' }}
              </UButton>
            </div>
          </template>
        </div>
      </template>
    </UModal>
  </div>
</template>
