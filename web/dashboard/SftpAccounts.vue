<script setup>
import { ref, computed } from 'vue'
import { submitted } from './access.js'
import TaskDialog from './TaskDialog.vue'
import OperatorFields from './OperatorFields.vue'
import CopyCommand from './CopyCommand.vue'
const props = defineProps({ model: Object, sample: Boolean, generate: Function })
const emit = defineEmits(['save', 'reset'])
const action = ref(''),
  user = ref(''),
  label = ref(''),
  home = ref(''),
  key = ref(''),
  secret = ref(''),
  saved = ref(false),
  downloaded = ref(''),
  problem = ref(''),
  selection = ref('')
const editing = computed(() => ['Add account', 'Edit'].includes(action.value))
const add = computed(() => action.value === 'Add account')
const current = computed(
  () => props.model?.rows.find((r) => r.username === selection.value) || props.model?.rows[0]
)
const invalid = computed(() =>
  user.value && !/^[a-z][a-z0-9_-]{0,31}$/.test(user.value)
    ? 'Use up to 32 lowercase letters, numbers, underscores or hyphens. Start with a letter.'
    : ''
)
const badKey = computed(
  () => key.value && !/^ssh-(ed25519|rsa) [A-Za-z0-9+/]+=*(?: [^\r\n]*)?$/.test(key.value.trim())
)
function clear() {
  secret.value = ''
  downloaded.value = ''
  key.value = ''
  saved.value = false
  problem.value = ''
}
function open(mode, row) {
  clear()
  emit('reset')
  action.value = mode
  user.value = row?.username || props.model.suggested
  home.value = row?.home || props.model.homes[0]
  label.value = row?.label || ''
}
function close() {
  clear()
  action.value = ''
}
async function make() {
  clear()
  const mode = action.value
  try {
    const pair = await props.generate()
    if (action.value === mode) {
      secret.value = pair.privateKey
      key.value = pair.publicKey
    }
  } catch {
    problem.value = 'Could not make a key here. Paste a public key instead.'
  }
}
// The commands name the file that was saved, also after another username.
const filename = computed(() => downloaded.value || user.value + '.key')
function download() {
  const a = document.createElement('a')
  a.href = URL.createObjectURL(new Blob([secret.value]))
  downloaded.value = user.value + '.key'
  a.download = downloaded.value
  a.click()
  URL.revokeObjectURL(a.href)
}
function submit(e) {
  const { password } = submitted(e)
  const payload = {
    action: action.value,
    username: user.value,
    ...(editing.value ? { home: home.value, label: label.value, publicKey: key.value.trim() } : {}),
    password
  }
  secret.value = ''
  saved.value = false
  emit('save', payload)
}
</script>
<template>
  <div class="pad">
    <div class="between wrap">
      <strong>SFTP accounts</strong
      ><UButton
        variant="link"
        class="btn"
        :disabled="!model?.homes?.length || model.loading || !!model.readError || !!model.locked || model.rows.length >= 10"
        @click="open('Add account')"
        >Add account</UButton
      >
    </div>
    <p v-if="!model">Not connected yet</p>
    <p v-else-if="model.loading" role="status">Reading accounts…</p>
    <p v-else-if="model.readError" role="alert" class="red">{{ model.readError }}</p>
    <template v-else-if="model.locked">
      <p role="status">{{ model.locked }}</p>
      <CopyCommand v-if="model.lockCommand" :command="model.lockCommand" />
    </template>
    <template v-else>
      <p v-if="model.problem" role="alert" class="red">{{ model.problem }}</p>
      <p v-if="model.leftOut?.length" role="status">
        Not restored, because these usernames already exist on this server: {{ model.leftOut.join(', ') }}. Add these accounts again with other names.
      </p>
      <p v-if="!model.homes.length">This site has no folder to share.</p>
      <p v-if="!model.rows.length">No SFTP accounts yet.</p>
      <p v-if="model.rows.length >= 10">This site has 10 accounts, the maximum.</p>
      <div class="taskTable" v-if="model.rows.length">
        <table>
          <thead>
            <tr>
              <th>Username</th>
              <th>Key</th>
              <th>Last used</th>
              <th>Status</th>
              <th>Actions</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in model.rows" :key="row.username">
              <td>{{ row.username }}</td>
              <td>
                {{ row.label }}<small>{{ row.fingerprint }}</small>
              </td>
              <td>{{ row.lastUsed ? row.lastUsed + ' UTC' : 'Never' }}</td>
              <td>
                {{ row.on ? 'On' : 'Off' }}<small v-if="row.problem" class="red">{{ row.problem }}</small>
              </td>
              <td>
                <div class="row wrap">
                  <UButton
                    variant="link"
                    class="link"
                    v-for="name in ['Edit', row.on ? 'Turn off' : 'Turn on', 'Remove']"
                    :key="name"
                    :disabled="!model.homes.length && ['Edit', 'Turn on'].includes(name)"
                    @click="open(name, row)"
                    >{{ name }}</UButton
                  >
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p>
        Whoever has an account can put files where your site may run them. They reach only this site. An
        account can also fill the disk.
      </p>
      <section class="taskReview" v-if="current">
        <h3>Connection details</h3>
        <label v-if="model.rows.length > 1" class="taskField"
          >Account<select
            class="taskInput"
            :value="current.username"
            @change="selection = $event.target.value"
          >
            <option v-for="row in model.rows" :key="row.username">{{ row.username }}</option>
          </select></label
        >
        <div class="taskGrid">
          <div
            v-for="[name, value] in [
              ['Host', model.host],
              ['Port', model.port],
              ['Username', current.username],
              ['Fingerprint', model.fingerprint]
            ].filter(([, value]) => value)"
            :key="name"
          >
            <strong>{{ name }}</strong><CopyCommand :command="String(value)" :key="value" />
          </div>
        </div>
        <CopyCommand
          :key="current.username"
          :command="'sftp -P ' + model.port + ' ' + current.username + '@' + model.host"
        />
        <p>Does it time out? Open port 2222 in your provider's firewall.</p>
      </section>
      <TaskDialog
        v-if="action"
        :title="action + ' · SFTP'"
        :busy="model.busy"
        :done="model.done"
        :error="model.error"
        :submit="action === 'Edit' ? 'Save changes' : action"
        :danger="action === 'Remove'"
        :disabled="!!invalid || badKey || (!!secret && !saved)"
        @submit="submit"
        @close="close"
      >
        <template v-if="editing">
          <label class="taskField"
            >Username<input
              v-model="user"
              class="taskInput"
              required
              :readonly="!add"
              @input="emit('reset')"
            /><small class="red" role="alert" v-if="invalid || model.nameError">{{
              invalid || model.nameError
            }}</small></label
          >
          <label class="taskField"
            >Protocol<select class="taskInput">
              <option>SFTP</option>
              <option disabled>SSH</option></select
            ><small>No shell access.</small></label
          >
          <label class="taskField"
            >Home<select class="taskInput" v-model="home" required>
              <option v-for="dir in model.homes" :key="dir">{{ dir }}</option></select
            ><small>The account starts here and can see all shared folders.</small></label
          >
          <label class="taskField"
            >Public key<textarea
              class="taskInput"
              v-model="key"
              :required="add"
              :readonly="!!secret"
              placeholder="ssh-ed25519 …"
            ></textarea
            ><small v-if="badKey" class="red"
              >Paste one Ed25519 (ssh-ed25519) or RSA (ssh-rsa) public key.</small
            ><small v-else-if="!add">Leave blank to keep the existing key.</small></label
          >
          <UButton variant="link" class="link" v-if="!secret" :disabled="!generate" @click="make"
            >Make a key in this browser</UButton
          >
          <p v-if="problem" class="red">{{ problem }}</p>
          <div class="taskReview" v-if="secret || downloaded">
            <template v-if="secret">
              <strong>Private key · Shown once</strong
              ><small v-if="sample">Design review only. This key does not work.</small>
              <CopyCommand :command="secret" />
              <div class="row wrap">
                <UButton variant="link" class="link" @click="download" :disabled="!user || !!invalid"
                  >Download</UButton
                ><UButton variant="link" class="link" @click="clear">Discard key</UButton>
              </div>
            </template>
            <template v-if="user && !invalid">
              <CopyCommand :command="'chmod 600 ' + filename" />
              <CopyCommand
                :command="'sftp -i ' + filename + ' -P ' + model.port + ' ' + user + '@' + model.host"
              />
            </template>
            <UCheckbox v-if="secret" label="I saved the private key" v-model="saved" />
          </div>
          <label class="taskField"
            >Public key label<input class="taskInput" v-model.trim="label" required
          /></label>
          <p v-if="add && model.first">This opens port 2222 for file transfer on your server.</p>
          <OperatorFields v-if="key || add" :sample="sample" />
        </template>
        <p v-else>
          {{ action }} {{ user }}?
          {{ action === 'Turn on' ? 'File access will resume.' : 'Open connections will end immediately.' }}
        </p>
        <OperatorFields v-if="action === 'Turn on'" :sample="sample" />
      </TaskDialog>
    </template>
  </div>
</template>
<style scoped>
.taskTable {
  overflow: auto;
}
table {
  width: 100%;
  text-align: left;
}
td,
th {
  padding: 10px;
}
td small {
  display: block;
  overflow-wrap: anywhere;
}
td {
  max-width: 18rem;
  overflow-wrap: anywhere;
}
.taskGrid > div {
  min-width: 0;
}
@media (max-width: 780px) {
  thead {
    position: absolute;
    clip-path: inset(100%);
  }
  tr,
  td {
    display: block;
  }
  tr {
    border-bottom: 1px solid var(--line);
  }
  td {
    max-width: none;
    padding: 4px;
  }
}
</style>
