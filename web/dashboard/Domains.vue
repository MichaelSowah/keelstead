<script setup>
import {addressChange} from './wordpress.js'
import { ref, computed } from 'vue'
import TaskDialog from './TaskDialog.vue'
import ReloadNotice from './ReloadNotice.vue'
import OperatorFields from './OperatorFields.vue'
import CertificateFields from './CertificateFields.vue'
import { domainNames, domainErrors, validName, certificateStatus } from './domainReview.js'
import { submitted } from './access.js'
import { siteURL } from './project.js'
const props = defineProps({ model: Object, privateSite: Boolean, sample: Boolean })
const emit = defineEmits(['action', 'lookup', 'close'])
const state = computed(() => props.model),
  name = ref(''),
  www = ref(false),
  mode = ref('redirect'),
  kind = ref(''),
  row = ref(),
  cert = ref()
const names = computed(() => (kind.value === 'add' ? domainNames(name.value, www.value) : [row.value?.name]))
const titles = {
  add: 'Add domains',
  edit: 'Edit domain',
  remove: 'Remove domain',
  main: 'Make main',
  automatic: 'Return to automatic HTTPS',
  install: 'Install certificate',
  details: 'Certificate details'
}
const main = computed(() => state.value.rows.find((r) => r.main))
const blocked = computed(
  () =>
    (kind.value === 'add' && (!names.value.length || !!problem.value)) ||
    (kind.value === 'install' && !!state.value.review?.missing.length) ||
    // A live site says first what these three do.
    (['remove', 'main', 'automatic'].includes(kind.value) && !!state.value.open && !state.value.facts)
)
const problem = computed(() => {
  if (kind.value !== 'add') return ''
  if (state.value.rows.length - 1 + names.value.length > 20) return 'You can have up to 20 aliases.'
  for (const n of names.value) {
    if (!validName(n)) return 'Enter complete domain names without wildcards or paths.'
    if (state.value.rows.some((r) => r.name === n)) return n + ' already belongs to this site.'
    if (state.value.dns[n] === 'missing') return domainErrors.dns_missing
    if (refused(n)) return n + ' · ' + domainErrors[state.value.dns[n]]
    if (!state.value.dns[n]) return state.value.checking === false && state.value.error ? 'DNS is not checked yet.' : 'Checking DNS…'
  }
  return ''
})
// A server also says why it refuses one name.
const refused = (n) => Object.hasOwn(domainErrors, state.value.dns[n] || '')
function open(action, item) {
  emit('close')
  kind.value = action
  row.value = item
  mode.value = item?.mode || 'redirect'
  name.value = ''
  www.value = false
  state.value.open?.(action, item)
}
function close() {
  kind.value = ''
  emit('close')
}
function includeWWW(on) {
  www.value = on
  emit('lookup', names.value)
}
function send(e) {
  if (kind.value === 'install') return cert.value.send(e)
  emit('action', kind.value, { names: names.value, mode: mode.value, ...submitted(e) })
}
</script>
<template>
  <div class="pad">
    <p v-if="model.loading">Reading domains…</p>
    <template v-else>
      <div class="taskRow">
        <strong>{{ model.rows.length ? model.rows.length - 1 + ' of 20 aliases' : 'No domains' }}</strong>
        <UButton variant="link" class="btn" :disabled="privateSite || !main || !!model.locked" @click="open('install')"
          >Install certificate</UButton
        >
        <UButton
          variant="link"
          class="primary"
          :disabled="privateSite || !main || !!model.locked || model.rows.length >= 21"
          @click="open('add')"
          >Add domains</UButton
        >
      </div>
      <p v-if="model.locked" class="banner" role="status">{{ model.locked }}</p>
      <p v-if="privateSite">Put the site online before adding domains.</p>
      <div v-else class="taskTable">
        <table>
          <thead>
            <tr>
              <th v-for="h in ['Domain', 'Role', 'Certificate', 'Expires', 'Status', 'Actions']">{{ h }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="d in model.rows" :key="d.name">
              <td data-label="Domain">
                <strong>{{ d.name }}</strong>
              </td>
              <td data-label="Role">
                {{ d.main ? 'Main' : d.mode === 'serve' ? 'Serves the site' : 'Redirects to main' }}
              </td>
              <td data-label="Certificate">
                <UButton variant="link" class="link" :aria-label="(d.issuer || 'Details') + ' · certificate of ' + d.name" @click="open('details', d)">{{
                  d.issuer || 'Details'
                }}</UButton><small>{{ d.source === 'automatic' ? 'Automatic' : 'Imported' }}</small>
              </td>
              <td data-label="Expires">{{ d.expiresAt || '—' }}</td>
              <td data-label="Status">
                <span :class="d.status === 'issued' ? '' : 'red'">{{ certificateStatus(d) }}</span>
              </td>
              <td>
                <div class="taskRow">
                  <small v-if="d.main">Make another domain the main one first.</small>
                  <template v-else>
                    <UButton
                      class="link"
                      variant="link"
                      :disabled="!!model.locked || !['issued', 'expiring', 'renew_by_hand'].includes(d.status)"
                      :aria-label="'Make main ' + d.name"
                      @click="open('main', d)"
                      >Make main</UButton
                    >
                    <small v-if="!['issued', 'expiring', 'renew_by_hand'].includes(d.status)"
                      >Wait for its certificate.</small
                    >
                    <UButton class="link" variant="link" :disabled="!!model.locked" :aria-label="'Edit ' + d.name" @click="open('edit', d)">Edit</UButton>
                    <UButton class="link red" variant="link" :disabled="!!model.locked" :aria-label="'Remove ' + d.name" @click="open('remove', d)">Remove</UButton>
                  </template>
                  <template v-if="d.source === 'imported'">
                    <UButton class="link" variant="link" :disabled="!!model.locked" :aria-label="'Replace the certificate of ' + d.name" @click="open('install', d)">Replace</UButton>
                    <UButton class="link" variant="link" :disabled="!!model.locked" :aria-label="'Return to automatic HTTPS for ' + d.name" @click="open('automatic', d)"
                      >Return to automatic HTTPS</UButton
                    >
                  </template>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-if="!kind && model.error" role="alert">{{ domainErrors[model.error] || model.error }}</p>
    </template>
    <TaskDialog
      v-if="kind"
      :title="titles[kind]"
      :submit="
        kind === 'details'
          ? ''
          : kind === 'install' && !model.review
            ? 'Check certificate'
            : kind === 'edit'
              ? 'Save changes'
              : titles[kind]
      "
      :disabled="blocked"
      :busy="model.busy || (kind !== 'add' && model.checking)"
      :done="model.done"
      :error="domainErrors[model.error] || model.error"
      :danger="kind === 'remove'"
      @close="close"
      @submit="send"
    >
      <CertificateFields
        v-if="kind === 'install'"
        ref="cert"
        :rows="model.rows"
        :row="row"
        :review="model.review"
        :sample="sample"
        :busy="model.busy"
        @check="emit('action', 'check', $event)"
        @install="emit('action', 'install', $event)"
        @reset="emit('close')"
      />
      <template v-else-if="kind === 'details'">
        <strong>{{ row.name }}</strong>
        <p>{{ row.issuer }} · {{ row.expiresAt }}</p>
        <p>
          SHA-256 · <code>{{ row.fingerprint || 'Not available' }}</code>
        </p>
        <p v-if="row.source === 'automatic'">Renews automatically</p>
      </template>
      <template v-else>
        <template v-if="kind === 'add'">
          <label class="taskField"
            >Domain names<textarea
              class="taskInput"
              v-model="name"
              @input="emit('lookup', domainNames($event.target.value, www))"
              placeholder="shop.example.com, blog.example.com"
              required
            />
          </label>
          <UCheckbox :model-value="www" @update:model-value="includeWWW" label="Add www too" />
          <p v-for="n in names">
            {{ n }} ·
            {{
              {
                ready: 'Ready',
                missing: 'No DNS record',
                other: 'Points to another address. This is fine behind a proxy such as Cloudflare.'
              }[model.dns[n]] || (refused(n) ? 'Not available' : 'Checking DNS…')
            }}
          </p>
          <p v-if="problem" class="red" role="alert">{{ problem }}</p>
        </template>
        <strong v-else>{{ row.name }}</strong>
        <template v-if="kind === 'add' || kind === 'edit'">
          <label class="taskRow"
            ><input type="radio" v-model="mode" value="redirect" /> Redirect to the main domain</label
          >
          <label class="taskRow"><input type="radio" v-model="mode" value="serve" /> Serve this site</label>
        </template>
        <template v-if="kind === 'main'">
          <p v-if="model.wordpress">{{addressChange}}</p>
          <p>{{ main.name }} → {{ row.name }}</p>
          <p>
            The site restarts. The old name keeps redirecting until you remove it. Staging copies become out
            of date.
          </p>
          <p>CI deployment keys belong to the old name and need to be made again.</p>
          <p>
            {{
              model.changesURL ? 'APP_URL changes to ' + siteURL(row.name) + '.' : 'APP_URL stays unchanged.'
            }}
          </p>
        </template>
        <p v-if="kind === 'remove'">{{ row.name }} stops working at once. Another site can then use it.</p>
        <p v-if="kind === 'automatic'">
          The imported key is deleted once the automatic certificate works. Older backups still hold it,
          encrypted.
        </p>
        <p v-if="kind === 'automatic' && model.facts?.together.length">
          These names use the same certificate and return with it: {{ model.facts.together.join(', ') }}
        </p>
        <p v-if="kind === 'automatic' && model.facts?.reloads === 2">
          Visitors keep the imported certificate until the automatic one is there.
        </p>
        <ReloadNotice :twice="model.facts?.reloads === 2" />
        <OperatorFields v-if="kind === 'main'" :sample="sample" />
      </template>
    </TaskDialog>
  </div>
</template>
