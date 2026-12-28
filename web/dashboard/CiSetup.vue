<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount, nextTick } from 'vue'
import { ciReasons, addressErrors } from './ci.js'
import { utcTime } from './project.js'
import LockNotice from './LockNotice.vue'
import CiKeys from './CiKeys.vue'
import CopyCommand from './CopyCommand.vue'
const props = defineProps({ model: Object, generate: Function, switchFirst: Boolean, sample: Boolean })
const emit = defineEmits([
  'guard',
  'close',
  'makeKey',
  'addKey',
  'discard',
  'stop',
  'allow',
  'setAddress',
  'setRunCommands'
])
const m = computed(() => props.model)
const name = ref(''),
  publicKey = ref(''),
  privateKey = ref(''),
  current = ref(''),
  manual = ref(false)
const generating = ref(false)
const keyBlock = ref(),
  nameInput = ref(),
  confirmBlock = ref()
const failedName = ref(''),
  submitting = ref(false)
let left = false,
  submission
const heading = ref(),
  toggle = ref()
const latest = computed(() => props.model.keys?.find((k) => k.id === current.value))
const asking = ref('')
let proceed
function ask(action, next) {
  asking.value = action
  proceed = next
  nextTick(() => confirmBlock.value?.focus())
}
function beforeLeave(next) {
  if (!privateKey.value || latest.value?.state !== 'waiting') return false
  ask('Leave page', next)
  return true
}
function close() {
  const next = () => emit('close')
  if (!beforeLeave(next)) next()
}
function unloading(event) {
  if (!privateKey.value || latest.value?.state !== 'waiting') return
  event.preventDefault()
  event.returnValue = ''
}
function hide() {
  const next = proceed
  forget()
  next?.()
}
function stay() {
  asking.value = ''
  proceed = null
  nextTick(() => keyBlock.value?.focus())
}
onMounted(() => {
  emit('guard', beforeLeave)
  window.addEventListener('beforeunload', unloading)
  if (!props.model.loading) focusPage()
})
function focusPage() {
  ;(props.switchFirst ? toggle.value?.$el : heading.value)?.focus()
}
onBeforeUnmount(() => {
  left = true
  window.removeEventListener('beforeunload', unloading)
  emit('guard', null)
  forget()
})
watch(
  () => [latest.value?.state, props.model.loading],
  ([state]) => {
    if (state === 'stopped' || (!state && current.value && !props.model.loading)) forget()
  }
)
const limit = computed(() =>
  (props.model.keys || []).filter((k) => k.state === 'waiting').length >= 5
    ? 'Five keys are waiting. Install or discard one first.'
    : (props.model.keys || []).filter((k) => ['active', 'old'].includes(k.state)).length >= 10
      ? 'Ten keys are active. Stop a key first.'
      : ''
)
const fallback = computed(() => manual.value || !props.generate || props.model.manual)
const nameProblem = computed(() =>
  name.value && !/^[a-z0-9-]+$/.test(name.value) ? 'Use lowercase letters, numbers and hyphens.' : ''
)
const keyProblem = computed(() =>
  fallback.value &&
  publicKey.value &&
  !/^ssh-ed25519 [A-Za-z0-9+/]+={0,2}(?: [^\r\n]*)?$/.test(publicKey.value)
    ? 'Paste one public key starting with ssh-ed25519.'
    : ''
)
async function create() {
  if (
    generating.value ||
    submitting.value ||
    !name.value ||
    nameProblem.value ||
    keyProblem.value ||
    props.model.busy ||
    props.model.locked ||
    limit.value
  )
    return
  failedName.value = ''
  let pair
  if (!fallback.value) {
    generating.value = true
    try {
      pair = await props.generate()
    } catch {
      manual.value = true
      return
    } finally {
      generating.value = false
    }
  }
  if (left) return
  if (!fallback.value && (!pair?.publicKey || !pair.privateKey)) {
    manual.value = true
    return
  }
  if (!pair && !publicKey.value) return
  // Only the public half enters the event. Wait for the matching accepted row.
  const attempt = Symbol()
  submission = { attempt, previous: props.model.created, name: name.value, secret: pair?.privateKey || '' }
  submitting.value = true
  emit(
    pair ? 'makeKey' : 'addKey',
    {
      name: name.value,
      publicKey: pair?.publicKey || publicKey.value.split(' ').slice(0, 2).join(' ')
    },
    () => {
      if (submission?.attempt === attempt) refuse()
    }
  )
}
function refuse() {
  if (left) return
  submission = null
  submitting.value = false
  failedName.value = props.model.error || 'Could not add the key. Check the name and try again.'
  nextTick(() => nameInput.value?.focus())
}
watch(
  () => [
    props.model.busy,
    props.model.error,
    props.model.created,
    props.model.loading,
    latest.value,
    props.model.keys?.length
  ],
  () => {
    const page = props.model
    if (!submission || page.busy || page.loading) return
    if (page.error || page.locked || page.reason) return refuse()
    if (!page.created || page.created === submission.previous) return refuse()
    const k = page.keys?.find((k) => k.id === page.created && k.name === submission.name)
    if (!k) return refuse()
    current.value = k.id
    privateKey.value = submission.secret
    submission = null
    submitting.value = false
    name.value = publicKey.value = ''
    nextTick(() => keyBlock.value?.focus())
  },
  { flush: 'post' }
)
function forget() {
  privateKey.value = ''
  asking.value = ''
  proceed = null
  submission = null
}
const host = ref(''),
  port = ref(''),
  hostEdited = ref(false),
  portEdited = ref(false)
const problems = computed(() => addressErrors(host.value, port.value))
const invalid = computed(() => problems.value.host || problems.value.port)
const changing = computed(() => host.value !== props.model.host || +port.value !== +props.model.port)
let sent = ''
watch(
  () => [props.model.loading, props.model.host, props.model.port, props.model.error],
  ([loading, h, p, error], previous) => {
    if (loading) return
    if (!hostEdited.value || host.value === h) {
      host.value = h ?? ''
      hostEdited.value = false
    }
    if (!portEdited.value || +port.value === +p) {
      port.value = p ?? ''
      portEdited.value = false
    }
    if (!changing.value || error) sent = ''
    if (previous?.[0] && !current.value) nextTick(focusPage)
  },
  { immediate: true }
)
function address() {
  const id = host.value + ' ' + port.value
  if (props.model.locked || invalid.value || !changing.value || sent === id) return
  sent = id
  emit('setAddress', { host: host.value, port: +port.value })
}
function download() {
  const url = URL.createObjectURL(new Blob([props.model.workflow], { type: 'text/yaml' }))
  const a = document.createElement('a')
  a.href = url
  a.download = props.model.workflowPath.split('/').pop()
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
</script>
<template>
  <div class="ci">
    <div class="between">
      <h2 ref="heading" tabindex="-1">Set up CI</h2>
      <UButton class="link" variant="link" @click="close">Back to deployments</UButton>
    </div>
    <p>GitHub builds and tests your project on its own computers and sends the result here.</p>
    <p v-if="sample" class="taskHint">
      Design review only. Keys, commands and workflow are examples. Do not use them on a server.
    </p>
    <LockNotice :model="m" />
    <p v-if="m.loading" role="status">Reading CI settings…</p>
    <div v-else-if="m.reason && !m.locked" class="banner">
      {{ ciReasons[m.reason] }}
      <CopyCommand v-if="m.reason === 'upgrade_needed'" :command="m.upgradeCommand" />
    </div>
    <fieldset v-else :disabled="!!m.locked" class="ci">
      <section class="card pad">
        <h2>1. Key</h2>
        <p class="taskHint">Last deployment by CI · {{ utcTime(m.lastUse) || 'Never' }}</p>
        <CiKeys
          :keys="m.keys || []"
          :shown="current"
          :busy="m.busy"
          @stop="emit('stop', $event)"
          @allow="emit('allow', $event)"
          @discard="emit('discard', $event)"
        />
        <div
          v-if="latest && (privateKey || latest.state === 'waiting')"
          class="taskReview"
          tabindex="-1"
          ref="keyBlock"
        >
          <template v-if="privateKey">
            <strong>Private key · DEPLOY_KEY</strong>
            <p>Shown only now. It was made in this browser and is not stored on your server.</p>
            <CopyCommand :command="privateKey" />
            <div v-if="asking" class="banner taskGap" role="group" ref="confirmBlock" tabindex="-1">
              <p>Copied it to GitHub? It cannot be shown again.</p>
              <div class="taskRow">
                <UButton variant="link" class="btn" @click="stay">Keep showing</UButton>
                <UButton variant="link" class="primary" @click="hide">{{ asking }}</UButton>
              </div>
            </div>
            <UButton v-else variant="link" class="link taskGap" @click="ask('Hide permanently')"
              >Hide permanently</UButton
            >
          </template>
          <template v-if="latest.install && latest.state === 'waiting'">
            <p class="taskGap">Run this once as root on the server</p>
            <CopyCommand :command="latest.install" />
          </template>
        </div>
        <div role="status">{{ latest?.state === 'active' ? 'Installed · ' + latest.name : m.done }}</div>
        <form v-if="!privateKey" @submit.prevent="create">
          <label class="taskField" for="ciName">Key name</label>
          <input
            id="ciName"
            ref="nameInput"
            class="taskInput"
            v-model.trim="name"
            autocomplete="off"
            placeholder="github-actions"
            required
            :disabled="m.busy || submitting || generating"
            @input="failedName = ''"
            aria-describedby="ciNameHelp"
            :aria-invalid="!!(nameProblem || failedName)"
          />
          <small id="ciNameHelp" :class="{ red: nameProblem || failedName }" aria-live="polite">
            {{ failedName || nameProblem || 'Letters a to z, numbers and hyphens.' }}
          </small>
          <template v-if="fallback">
            <p>This browser cannot make a key. Run this on your computer and keep the private key there.</p>
            <CopyCommand :command="m.localCommand" />
            <label class="taskField" for="ciPublic">Public key</label>
            <textarea
              id="ciPublic"
              class="taskInput"
              v-model.trim="publicKey"
              required
              autocomplete="off"
              :disabled="m.busy || submitting"
              :aria-invalid="!!keyProblem"
              :aria-describedby="keyProblem ? 'ciPublicError' : undefined"
            ></textarea>
            <small v-if="keyProblem" id="ciPublicError" class="red">{{ keyProblem }}</small>
          </template>
          <p v-if="limit" class="banner">{{ limit }}</p>
          <UButton
            class="btn taskGap"
            type="submit"
            variant="link"
            :disabled="
              submitting ||
              generating ||
              m.busy ||
              !!limit ||
              !name ||
              !!nameProblem ||
              !!keyProblem ||
              (fallback && !publicKey)
            "
            :loading="m.busy || generating || submitting"
            >{{ fallback ? 'Add key' : 'Make key' }}</UButton
          >
        </form>
        <p v-if="m.error && m.error !== failedName" role="alert" class="red">{{ m.error }}</p>
        <details>
          <summary>What the terminal may answer</summary>
          <p>
            <strong>Root cannot log in with a key on this server.</strong> Ask the administrator whether CI
            access is allowed.
          </p>
          <p><strong>This key is already in the file.</strong> Make a separate key for this site.</p>
          <p>
            <strong>Another program supplies the keys.</strong> Ask the administrator to review how the server
            accepts SSH keys.
          </p>
        </details>
      </section>
      <section class="card pad">
        <h2>2. Values for GitHub</h2>
        <p>The address that GitHub uses to reach your server.</p>
        <div class="taskGrid">
          <div>
            <label for="ciHost">Server address</label>
            <input
              id="ciHost"
              class="taskInput"
              v-model.trim="host"
              @input="hostEdited = true"
              @blur="address"
              @keydown.enter.prevent="address"
              :aria-invalid="hostEdited && !!problems.host"
              :aria-describedby="hostEdited && problems.host ? 'ciHostError' : undefined"
            />
            <small v-if="hostEdited && problems.host" id="ciHostError" class="red">{{ problems.host }}</small>
          </div>
          <div>
            <label for="ciPort">SSH port</label>
            <input
              id="ciPort"
              class="taskInput"
              type="number"
              v-model="port"
              @input="portEdited = true"
              @blur="address"
              @keydown.enter.prevent="address"
              :aria-invalid="portEdited && !!problems.port"
              :aria-describedby="portEdited && problems.port ? 'ciPortError' : undefined"
            />
            <small v-if="portEdited && problems.port" id="ciPortError" class="red">{{ problems.port }}</small>
          </div>
        </div>
        <div class="taskTable taskGap">
          <table>
            <thead>
              <tr>
                <th>Name</th>
                <th>Kind</th>
                <th>Value</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in m.values" :key="row.name">
                <td data-label="Name">{{ row.name }}</td>
                <td data-label="Kind">{{ row.kind }}</td>
                <td data-label="Value">
                  <CopyCommand
                    v-if="row.value"
                    :command="row.value"
                    :disabled="!!invalid || changing"
                  /><template v-else>{{
                    privateKey ? 'Copy the private key in step 1.' : 'Use the private key you saved.'
                  }}</template>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <a
          class="link"
          v-if="m.settingsURL"
          :aria-disabled="!!m.locked"
          :href="m.locked ? undefined : m.settingsURL"
          target="_blank"
          rel="noopener noreferrer"
          >GitHub secrets and variables ↗</a
        >
        <p v-else>In your GitHub repository, open Settings → Secrets and variables → Actions.</p>
      </section>
      <section class="card pad">
        <h2>3. Workflow file</h2>
        <p>{{ m.workflowPath }}</p>
        <p v-if="m.kind === 'files'">
          It installs the Composer packages at GitHub. This server does not run Composer for CI.
        </p>
        <CopyCommand :command="m.workflow" />
        <UButton class="btn taskGap" variant="link" @click="download">Download</UButton>
        <details>
          <summary>Other CI services</summary>
          <ol>
            <li>Install a separate key for this site. Store the private key as a secret in CI.</li>
            <li>
              Use the address, port and known hosts line above. Ask for status to get the current revision.
            </li>
            <li v-if="m.kind === 'files'">
              Install dependencies, build assets, run tests and zip the files including vendor. Send the ZIP
              with <code>deploy-files REVISION COMMIT SIZE SHA256</code>.
            </li>
            <li v-else>
              Build and test your image. Send <code>deploy REVISION IMAGE</code> with its digest.
            </li>
            <li>After a lost connection, ask for status before trying again.</li>
          </ol>
        </details>
      </section>
      <section class="card pad">
        <div class="taskRow">
          <strong>Let CI run saved commands</strong>
          <UButton
            ref="toggle"
            class="btn"
            variant="link"
            role="switch"
            aria-label="Let CI run saved commands"
            :aria-checked="m.runCommands"
            :disabled="m.busy"
            @click="emit('setRunCommands', !m.runCommands)"
            >{{ m.runCommands ? 'On' : 'Off' }}</UButton
          >
        </div>
        <p class="taskHint">
          Applies to current and future commands. Commands that create files always run. A push that runs data
          commands makes a backup first.
        </p>
      </section>
    </fieldset>
  </div>
</template>
<style scoped>
.ci {
  min-width: 0;
  display: grid;
  gap: 16px;
  grid-template-columns: minmax(0, 1fr);
  overflow-wrap: anywhere;
}
.ci > section,
.ci > div,
.ci > p {
  width: 100%;
  min-width: 0;
}
.ci h2 {
  margin: 0;
}
.ci th:last-child {
  text-align: left;
}
.ci td :deep(.command) {
  margin-top: 0;
}
.ci :deep(summary) {
  cursor: pointer;
  margin-top: 14px;
  font-weight: 550;
}
.ci p + p,
.ci h2 + p {
  margin-top: 6px;
}
.ci ol {
  list-style: decimal;
  padding-left: 20px;
}
.ci td {
  vertical-align: middle;
}
.ci td:last-child {
  width: 55%;
  text-align: left;
}
.ci :deep(.command) {
  min-width: 0;
  max-width: 100%;
}
.ci [role='switch'][aria-checked='true'] {
  color: var(--blue);
  border-color: currentColor;
}
.ci :deep([role='switch']) {
  scroll-margin: 120px;
}
@media (max-width: 700px) {
  .ci td:last-child {
    width: 100%;
  }
}
</style>
