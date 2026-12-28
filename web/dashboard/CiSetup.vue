<script setup>
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { ciReasons, addressErrors } from './ci.js'
import CiKeys from './CiKeys.vue'
import CopyCommand from './CopyCommand.vue'
const props = defineProps({ model: Object, generate: Function, switchFirst: Boolean, sample: Boolean })
const emit = defineEmits([
  'close',
  'makeKey',
  'addKey',
  'discard',
  'stop',
  'allow',
  'setAddress',
  'setRunCommands'
])
const m = props.model
const name = ref(''),
  publicKey = ref(''),
  privateKey = ref(''),
  current = ref(''),
  manual = ref(false)
const generating = ref(false)
let left = false
onUnmounted(() => {
  left = true
  forget()
})
const heading = ref(),
  toggle = ref()
onMounted(() => (props.switchFirst ? toggle.value?.$el : heading.value)?.focus())
const latest = computed(() => m.keys.find((k) => k.id === current.value))
watch(
  () => latest.value?.state,
  (state) => {
    if (state === 'stopped' || (!state && current.value)) forget()
  }
)
const limit = computed(() =>
  m.keys.filter((k) => k.state === 'waiting').length >= 5
    ? 'Five keys are waiting. Install or discard one first.'
    : m.keys.filter((k) => ['active', 'old'].includes(k.state)).length >= 10
      ? 'Ten keys are active. Stop a key first.'
      : ''
)
const fallback = computed(() => manual.value || !props.generate || m.manual)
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
  if (generating.value || !name.value || nameProblem.value || keyProblem.value || m.busy || limit.value)
    return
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
  if (left || (!pair && !publicKey.value)) return
  // The private half is scoped to this view. Only the public half enters the event.
  privateKey.value = pair?.privateKey || ''
  current.value = ''
  emit(pair ? 'makeKey' : 'addKey', {
    name: name.value,
    publicKey: pair?.publicKey || publicKey.value.split(' ').slice(0, 2).join(' ')
  })
}
watch(
  () => m.created,
  (id) => {
    if (!id) return
    if (!privateKey.value && !publicKey.value) return
    current.value = id
    name.value = publicKey.value = ''
  }
)
watch(
  () => m.error,
  (error) => {
    if (error && !current.value) privateKey.value = ''
  }
)
function forget() {
  privateKey.value = ''
}
const host = ref(m.host),
  port = ref(m.port)
const problems = computed(() => addressErrors(host.value, port.value))
const invalid = computed(() => problems.value.host || problems.value.port)
watch([host, port], () => {
  if (!invalid.value) emit('setAddress', { host: host.value, port: +port.value })
})
function download() {
  const url = URL.createObjectURL(new Blob([m.workflow], { type: 'text/yaml' }))
  const a = document.createElement('a')
  a.href = url
  a.download = m.workflowPath.split('/').pop()
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
</script>
<template>
  <div class="ci">
    <div class="between">
      <h2 ref="heading" tabindex="-1">Set up CI</h2>
      <UButton class="link" variant="link" @click="emit('close')">Back to deployments</UButton>
    </div>
    <p>GitHub builds and tests your project on its own computers and sends the result here.</p>
    <p v-if="sample" class="taskHint">
      Design review only. Keys, commands and workflow are examples. Do not use them on a server.
    </p>
    <p v-if="m.loading" role="status">Reading CI settings…</p>
    <div v-else-if="m.reason" class="banner">
      {{ ciReasons[m.reason] }}
      <CopyCommand v-if="m.reason === 'upgrade_needed'" :command="m.upgradeCommand" />
    </div>
    <template v-else>
      <section class="card pad">
        <h2>1. Key</h2>
        <p class="taskHint">Last deployment by CI · {{ m.lastUse || 'Never' }}</p>
        <CiKeys
          :keys="m.keys"
          :shown="current"
          :busy="m.busy"
          @stop="emit('stop', $event)"
          @allow="emit('allow', $event)"
          @discard="emit('discard', $event)"
        />
        <div v-if="latest && (privateKey || latest.state === 'waiting')" class="taskReview">
          <template v-if="privateKey">
            <strong>Private key · DEPLOY_KEY</strong>
            <p>Shown only now. It was made in this browser and is not stored on your server.</p>
            <CopyCommand :command="privateKey" />
            <UButton variant="link" class="link taskGap" @click="forget">Hide permanently</UButton>
          </template>
          <template v-if="latest.install && latest.state === 'waiting'">
            <p class="taskGap">Run this once as root on the server</p>
            <CopyCommand :command="latest.install" />
          </template>
        </div>
        <div role="status">{{ latest?.state === 'active' ? 'Installed · ' + latest.name : m.done }}</div>
        <form v-if="!privateKey" @submit.prevent="create">
          <label class="taskField"
            >Key name<input
              aria-label="Key name"
              class="taskInput"
              v-model.trim="name"
              autocomplete="off"
              placeholder="github-actions"
              required
              :disabled="m.busy || generating"
            />
            <small :class="{ red: nameProblem }" aria-live="polite">{{
              nameProblem || 'Letters a to z, numbers and hyphens.'
            }}</small></label
          >
          <template v-if="fallback">
            <p>This browser cannot make a key. Run this on your computer and keep the private key there.</p>
            <CopyCommand :command="m.localCommand" />
            <label class="taskField"
              >Public key<textarea
                aria-label="Public key"
                class="taskInput"
                v-model.trim="publicKey"
                required
                autocomplete="off"
              ></textarea
              ><small v-if="keyProblem" class="red">{{ keyProblem }}</small></label
            >
          </template>
          <p v-if="limit" class="banner">{{ limit }}</p>
          <UButton
            class="btn taskGap"
            type="submit"
            variant="link"
            :disabled="
              generating ||
              m.busy ||
              !!limit ||
              !name ||
              !!nameProblem ||
              !!keyProblem ||
              (fallback && !publicKey)
            "
            :loading="m.busy || generating"
            >{{ fallback ? 'Add key' : 'Make key' }}</UButton
          >
        </form>
        <p v-if="m.error" role="alert" class="red">{{ m.error }}</p>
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
          <label
            >Server address<input class="taskInput" v-model.trim="host" /><small
              class="red"
              v-if="problems.host"
              >{{ problems.host }}</small
            ></label
          >
          <label
            >SSH port<input class="taskInput" type="number" v-model="port" /><small
              class="red"
              v-if="problems.port"
              >{{ problems.port }}</small
            ></label
          >
        </div>
        <div v-if="!invalid" class="taskTable taskGap">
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
                  <CopyCommand v-if="row.value" :command="row.value" /><template v-else>{{
                    privateKey ? 'Copy the private key in step 1.' : 'Use the private key you saved.'
                  }}</template>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <a class="link" v-if="m.settingsURL" :href="m.settingsURL" target="_blank" rel="noopener noreferrer"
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
    </template>
  </div>
</template>
<style scoped>
.ci {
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
