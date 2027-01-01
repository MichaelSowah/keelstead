<script setup>
import { ref, shallowRef, computed, watch, onMounted, onBeforeUnmount, nextTick } from 'vue'
import { ciReasons, ciClosed, ciWaits, ciPlaces, ciForm, ciBranch, ciWorkflowMessages, packPath, ofRepository, addedKey, addressErrors } from './ci.js'
import { utcTime } from './project.js'
import LockNotice from './LockNotice.vue'
import CiKeys from './CiKeys.vue'
import CopyCommand from './CopyCommand.vue'
import CiPush from './CiPush.vue'
const props = defineProps({ model: Object, type: Number, generate: Function, switchFirst: Boolean, sample: Boolean, addressLocked: Boolean })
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
let left = false
const submission = shallowRef(null)
const heading = ref(),
  toggle = ref(),
  keyHeading = ref()
// Where the key will be kept at GitHub. Each place has its own values and file.
const place = ref('environment')
const staticFiles = computed(()=>props.model.outputFolder!=null)
const goFiles = computed(()=>props.model.mainPackage!=null)
const mainPackage = ref('')
watch(()=>props.model.mainPackage, value=>{ mainPackage.value=value || '' },{immediate:true})
const mainError = computed(()=> goFiles.value && mainPackage.value!=='.' && !packPath(mainPackage.value.replace(/^\.\//,'')))
const packing=ref('')
watch(()=>props.model.outputFolder, path=>{if(path!=null) packing.value=path},{immediate:true})
watch(()=>props.model.pack, paths=>{if(paths)packing.value=paths.join('\n')},{immediate:true})
const paths=computed(()=>packing.value.split(/\r?\n/).map(p=>p.trim()).filter(Boolean))
const pathError = computed(() => {
  if (staticFiles.value)
    return packing.value === '.' || packPath(packing.value) ? '' : 'Enter a folder inside the project, such as dist.'
  if (!goFiles.value && !props.model.pack) return ''
  if ((!goFiles.value && !paths.value.length) || !paths.value.every(packPath))
    return 'Enter a relative path inside the project on each line.'
  return paths.value.length > 200 ? 'Enter up to 200 paths. Name a folder instead of its files.' : ''
})
const form = computed(() => {
  const base=ciForm(props.model,place.value)
  if (!props.model.pack && !staticFiles.value && !goFiles.value) return base
  return {...base, workflow: pathError.value || mainError.value ? '' : base.previewWorkflow?.(paths.value,mainPackage.value)}
})
const groups = computed(() => {
  const environment = place.value === 'environment'
  const repository = row => environment && ofRepository(row.name)
  const values = form.value.values
  const result = ['secret', 'variable'].map(kind => ({
    kind,
    label: kind === 'secret' ? 'Secret' : 'Variables',
    where: environment
      ? kind === 'secret' ? 'Environment secrets' : 'Environment variables'
      : 'Settings → Secrets and variables → Actions → tab ' + (kind === 'secret' ? 'Secrets' : 'Variables'),
    rows: values.filter(row => row.kind === kind && !repository(row))
  }))
  const rows = values.filter(repository)
  if (rows.length) result.push({
    kind: 'repository', label: 'Repository variables',
    where: 'Settings → Secrets and variables → Actions → tab Variables', rows
  })
  return result
})
const waits = computed(() => ciWaits(props.model))
const latest = computed(() => props.model.keys?.find((k) => k.id === current.value))
const asking = ref('')
let proceed
function ask(action, next) {
  asking.value = action
  proceed = next
  nextTick(() => confirmBlock.value?.focus())
}
// The private key exists only here. While its request is on the way, or nobody
// knows whether the server has the other half, it cannot be seen yet.
const unsaved = () => !!submission.value?.secret || (!!privateKey.value && latest.value?.state === 'waiting')
function beforeLeave(next) {
  if (!unsaved()) return false
  ask('Leave page', next)
  return true
}
function close() {
  const next = () => emit('close')
  if (!beforeLeave(next)) next()
}
function unloading(event) {
  if (!unsaved()) return
  event.preventDefault()
  event.returnValue = ''
}
function hide() {
  const next = proceed
  forget()
  if (next) next()
  else nextTick(() => (keyBlock.value || keyHeading.value)?.focus())
}
function stay() {
  stopAsking()
  nextTick(() => (keyBlock.value || nameInput.value)?.focus())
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
  name.value && !/^[a-z0-9-]+$/.test(name.value)
    ? 'Use lowercase letters, numbers and hyphens.'
    : name.value.length > 32
      ? 'Use at most 32 characters.'
      : ''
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
    waits.value ||
    limit.value
  )
    return
  failedName.value = ''
  // The server takes the same key twice, so a repeat can never make two.
  const kept = submission.value
  let pair = kept && { publicKey: kept.publicKey, privateKey: kept.secret }
  if (!pair && !fallback.value) {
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
  if (!kept && !fallback.value && (!pair?.publicKey || !pair.privateKey)) {
    manual.value = true
    return
  }
  if (!pair && !publicKey.value) return
  // Only the public half enters the event. Wait for the matching accepted row.
  const attempt = Symbol()
  const payload = {
    name: kept?.name || name.value,
    publicKey: pair?.publicKey || publicKey.value.split(' ').slice(0, 2).join(' ')
  }
  submission.value = { ...payload, attempt, secret: pair?.privateKey || '', unsure: !!kept }
  submitting.value = true
  emit(pair ? 'makeKey' : 'addKey', payload, (answer) => {
    if (submission.value?.attempt === attempt) refuse(answer)
  })
}
// The answer is unknown if the server can have the key, and known if it had this
// key before and it no longer waits. After an unknown one, no other refusal says
// that the server does not have it.
function refuse(answer) {
  if (left) return
  const sent = submission.value
  const keep = sent.secret && answer !== 'known' && (sent.unsure || answer === 'unknown')
  submission.value = keep ? { ...sent, unsure: true } : null
  if (!keep) stopAsking()
  submitting.value = false
  failedName.value = props.model.error || 'Could not add the key. Check the name and try again.'
  if (!asking.value) nextTick(() => nameInput.value?.focus())
}
watch(
  () => [props.model.busy, props.model.loading, props.model.keys, props.model.keys?.length],
  () => {
    if (!submission.value) return
    const k = addedKey(props.model, submission.value)
    if (!k) return
    current.value = k.id
    privateKey.value = submission.value.secret
    submission.value = null
    submitting.value = false
    name.value = publicKey.value = failedName.value = ''
    if (!asking.value) nextTick(() => keyBlock.value?.focus())
  },
  { flush: 'post' }
)
function forget() {
  privateKey.value = ''
  submission.value = null
  stopAsking()
}
function stopAsking() {
  asking.value = ''
  proceed = null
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
  () => [props.model.loading, props.model.host, props.model.port, props.model.addressError],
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
  if (props.model.locked || props.addressLocked || invalid.value || !changing.value || sent === id) return
  sent = id
  emit('setAddress', { host: host.value, port: +port.value })
}
function download() {
  const url = URL.createObjectURL(new Blob([form.value.workflow], { type: 'text/yaml' }))
  const a = document.createElement('a')
  a.href = url
  a.download = form.value.workflowPath.split('/').pop()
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
    <p v-if="m.stale" class="banner" role="status">{{ m.stale }}</p>
    <p v-if="m.loading" role="status">Reading CI settings…</p>
    <div v-else-if="ciClosed(m) && !m.locked" class="banner">
      {{ ciReasons[m.reason] }}
    </div>
    <fieldset v-else-if="!m.locked || !m.unread" :disabled="!!m.locked" class="ci">
      <section class="card pad">
        <h2 ref="keyHeading" tabindex="-1">1. Key</h2>
        <p class="taskHint">Last deployment by CI · {{ utcTime(m.lastUse) || 'Never' }}</p>
        <CiPush v-if="m.last" :push="m.last" :check="m.check" :type="type" />
        <p v-if="waits && !m.locked" class="banner taskGap">{{ waits }}</p>
        <CiKeys
          :keys="m.keys || []"
          :shown="current"
          :busy="m.busy"
          @stop="emit('stop', $event)"
          @allow="emit('allow', $event)"
          @discard="emit('discard', $event)"
        />
        <p v-if="m.kind === 'files' && m.keys?.length" class="taskHint">
          To end a check of files from CI, stop its key.
        </p>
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
        <div v-if="asking && !privateKey" class="banner taskGap" role="group" ref="confirmBlock" tabindex="-1">
          <p>
            The key is not ready yet. If you leave, its private key is lost. If {{ submission?.name }} waits in
            the list then, discard it, because nothing can use it.
          </p>
          <div class="taskRow">
            <UButton variant="link" class="btn" @click="stay">Stay here</UButton>
            <UButton variant="link" class="primary" @click="hide">{{ asking }}</UButton>
          </div>
        </div>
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
            :readonly="!!submission?.unsure"
            @input="failedName = ''"
            aria-describedby="ciNameHelp"
            :aria-invalid="!!(nameProblem || failedName)"
          />
          <small id="ciNameHelp" :class="{ red: nameProblem || failedName }" aria-live="polite">
            {{ failedName || nameProblem || 'Letters a to z, numbers and hyphens, at most 32.' }}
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
              !!waits ||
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
        <fieldset class="places">
          <legend>Where will you keep the key at GitHub?</legend>
          <label v-for="(option, id) in ciPlaces" :key="id">
            <input v-model="place" type="radio" name="ciPlace" :value="id" :disabled="id === 'repository' && !m.repository" />
            <span>
              {{ option.label }}
              <small class="taskHint">{{ option.text }}</small>
            </span>
          </label>
        </fieldset>
        <p class="taskGap">The address that GitHub uses to reach your server.</p>
        <div class="taskGrid">
          <div>
            <label for="ciHost">Server address</label>
            <input
              id="ciHost"
              class="taskInput"
              :disabled="addressLocked"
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
              :disabled="addressLocked"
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
        <small v-if="addressLocked">Your role cannot do this.</small>
        <p v-if="m.addressError" role="alert" class="red">{{ m.addressError }}</p>
        <p class="taskHint taskGap">GitHub hides secrets and shows variables. In the wrong place the workflow cannot find them.</p>
        <div class="taskLine" v-for="group in groups" :key="group.kind">
          <h3>{{ group.label }}</h3>
          <p>{{ group.where }}</p>
          <p v-if="!group.rows.length" class="taskHint">No values in this group.</p>
          <div v-else class="taskTable taskGap">
          <table :aria-label="group.label">
            <thead>
              <tr>
                <th>Name</th>
                <th>Value</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in group.rows" :key="row.name">
                <td data-label="Name">
                  {{ row.name }}
                </td>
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
        </div>
        <a
          class="link"
          v-if="m.settings?.[place]"
          :aria-disabled="!!m.locked"
          :href="m.locked ? undefined : m.settings[place]"
          target="_blank"
          rel="noopener noreferrer"
          >{{ place === 'environment' ? 'GitHub environments' : 'GitHub secrets and variables' }} ↗</a
        >
        <template v-if="place === 'environment'">
          <p>
            In your GitHub repository, open Settings → Environments. Make the environment
            <strong>{{ m.environment }}</strong> and allow only {{ ciBranch(m) }} to deploy. Add the values there.
          </p>
        </template>
        <template v-else>
          <p>In your GitHub repository, open Settings → Secrets and variables → Actions.</p>
          <p class="taskHint">If GitHub refuses a name because the address is very long, use the environment.</p>
        </template>
        <p class="taskHint">
          Whoever can push to {{ ciBranch(m) }} can put a version online. <template v-if="!staticFiles">A version can read and change the data
          and the variables of this site.</template><template v-else>After a push, only the two newest versions keep their files. You can no longer roll back to older ones.</template>
        </p>
      </section>
      <section class="card pad">
        <h2>3. Workflow file</h2>
        <p v-if="form.workflowPath">{{ form.workflowPath }}</p>
        <template v-if="staticFiles">
          <p>A static site has no variables on the server. Addresses that the browser needs belong in the build.</p>
          <label class="taskField">Output folder
            <input class="taskInput" v-model.trim="packing" :disabled="!ciForm(m,place).previewWorkflow" />
          </label>
          <p v-if="pathError" class="red" role="alert">{{pathError}}</p>
          <p v-if="!ciForm(m,place).previewWorkflow && !m.workflowReason">Not connected yet</p>
        </template>
        <template v-else-if="goFiles">
          <label class="taskField">Main package
            <input class="taskInput" v-model.trim="mainPackage" spellcheck="false" :disabled="!ciForm(m,place).previewWorkflow" />
          </label>
          <p v-if="mainError" class="red" role="alert">Enter a folder inside the project, such as ./cmd/api.</p>
          <label class="taskField">Other files to send
            <textarea class="taskInput" rows="4" spellcheck="false" v-model="packing" :disabled="!ciForm(m,place).previewWorkflow"></textarea>
          </label>
          <small>One path per line. This only changes the workflow shown here.</small>
          <p v-if="pathError" class="red" role="alert">{{pathError}}</p>
          <p v-if="!ciForm(m,place).previewWorkflow">Not connected yet</p>
        </template>
        <template v-else-if="m.pack">
          <label class="taskField">Folders to pack
            <textarea class="taskInput" rows="5" spellcheck="false" v-model="packing" :disabled="!ciForm(m,place).previewWorkflow"></textarea>
          </label>
          <small>One path per line. This only changes the workflow shown here.</small>
          <p class="red" role="alert" v-if="pathError">{{pathError}}</p>
          <p v-if="!ciForm(m,place).previewWorkflow">Not connected yet</p>
        </template>
        <p v-else-if="m.python">The packages are installed at GitHub and sent with the files.</p>
        <p v-else-if="m.kind === 'files'">
          It installs the Composer packages at GitHub. This server does not run Composer for CI.
        </p>
        <p v-if="m.workflowReason" class="banner">{{ ciWorkflowMessages[staticFiles && m.workflowReason === 'project_folder' ? 'public_folder' : m.workflowReason] }}</p>
        <template v-else-if="form.workflow">
          <p>
            Add this file to {{ ciBranch(m) }}, because a push works only with the file on that branch.
            <template v-if="m.branch"
              >Add it to the default branch as well if you want the button Run workflow, which GitHub shows only
              then.</template
            >
          </p>
          <CopyCommand :command="form.workflow" />
          <UButton class="btn taskGap" variant="link" @click="download">Download</UButton>
        </template>
        <template v-if="m.files?.length">
          <p class="taskGap">Copy these files to the paths they name. The workflow needs them.</p>
          <details v-for="file in m.files" :key="file.path">
            <summary>{{ file.path }}</summary>
            <CopyCommand :command="file.text" />
          </details>
        </template>
        <details>
          <summary>Other CI services</summary>
          <ol>
            <li>Install a separate key for this site. Store the private key as a secret in CI.</li>
            <li>
              Use the address, port and known hosts line above. Ask for status to get the current revision.
            </li>
            <li v-if="staticFiles">Pack the finished output folder and send the ZIP with <code>deploy-files REVISION COMMIT SIZE SHA256</code>.</li>
            <li v-else-if="m.pack || goFiles">Build and test for the server’s platform. Pack the selected paths and send the ZIP with <code>deploy-files REVISION COMMIT SIZE SHA256</code>.</li>
            <li v-else-if="m.python">Pack <code>python_packages</code> with the files and send the ZIP with <code>deploy-files REVISION COMMIT SIZE SHA256</code>.</li>
            <li v-else-if="m.kind === 'files'">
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
      <section v-if="!staticFiles" class="card pad">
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
          Applies to current and future commands. Commands that create files always run.
          <template v-if="!m.noBackup">A push that runs data commands makes a backup first.</template>
        </p>
        <p class="taskHint">
          <template v-if="m.noBackup">{{ m.noBackup }}</template>
          <template v-else
            >A migration of a MySQL database cannot be undone. If one fails halfway, the database stays as it is
            then, and only the backup has the state from before.</template
          >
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
.places {
  border: 0;
  margin: 0;
  padding: 0;
  min-width: 0;
}
.places legend {
  font-weight: 550;
}
.places label {
  display: flex;
  gap: 8px;
  align-items: flex-start;
  margin-top: 8px;
}
.places input {
  flex: none;
  width: 16px;
  height: 16px;
  margin: 3px 0 0;
  accent-color: var(--blue);
}
.places small {
  display: block;
}
.ci td small {
  display: block;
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
