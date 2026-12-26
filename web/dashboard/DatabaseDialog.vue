<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import Modal from '@nuxt/ui/components/Modal.vue'
import FlowSelect from './FlowSelect.vue'
import CopyCommand from './CopyCommand.vue'
import DatabaseProgress from './DatabaseProgress.vue'
import DatabaseConnect from './DatabaseConnect.vue'
import DatabaseEngine from './DatabaseEngine.vue'
import DatabaseFile from './DatabaseFile.vue'
import {
  applicationUser,
  engines,
  importProblem,
  nameProblem,
  permissions,
  suggestedOwner
} from './database.js'

const props = defineProps({ model: { type: Object, required: true } })
const emit = defineEmits(['close'])
const { action, site, database, user, continuing, requires } = props.model
const creating = action === 'database-create'
const adding = action === 'database-user-add'
const removing = action === 'database-user-remove'
const application = action === 'database-app-password'
const details = action === 'details'
const importing = action === 'database-import'
const exporting = action === 'database-export'
const inspecting = action === 'inspect'
const computer = ref(false)
const file = ref(null)
const transfer = computed(() => importing || exporting || !!file.value)
const resume = continuing && (creating || adding || removing)
const resumeLabel = creating ? 'Continue setup' : adding ? 'Continue adding' : 'Finish removing'
const title = resume
  ? resumeLabel
  : {
      'database-import': 'Import database',
      'database-export': 'Export database',
      inspect: 'Database user',
      'database-create': 'New database',
      'database-user-add': 'Add user',
      'database-user-remove': 'Remove user?',
      'database-app-password': continuing ? 'Continue password change?' : 'Change application password?',
      'database-user-password': continuing ? 'Continue password change?' : 'Change password?',
      details: 'Connection details'
    }[action]
const submitLabel = computed(() => {
  if (resume) return resumeLabel
  if (importing) return 'Import file'
  if (exporting) return 'Prepare export'
  if (creating) return file.value ? 'Create and import' : 'Create database'
  if (adding) return 'Add user'
  if (removing) return 'Remove user'
  return continuing ? 'Continue' : 'Change password'
})
const name = ref(user?.name || (creating && database?.name) || '')
const engine = ref(database?.engine.split('-')[0] || 'postgresql')
const owner = ref(database?.owner || '')
const nameError = ref('')
const ownerError = ref('')
watch(name, () => {
  nameError.value = ''
})
watch(owner, () => {
  ownerError.value = ''
})
watch(name, (next, previous) => {
  if (!owner.value || owner.value === suggestedOwner(previous)) owner.value = suggestedOwner(next)
})
const choices = site.db.filter((db) => !db.removing && db.status === 'ready').map((db) => db.name)
const selected = ref(database?.name || choices[0])
const permission = ref(user?.permission || 'read')
const access = {
  read: 'Read every table, including tables created later.',
  write: 'Read, add, change and delete rows. Table structure stays protected.',
  migration: 'Read and write rows and create, change or drop tables in this database.'
}
const busy = ref('')
const phase = ref(0)
const phases = ref(0)
const error = ref('')
const message = ref('')
const detail = ref('')
const created = ref(null)
const password = ref('')
const copied = ref(false)
const copyFailed = ref(false)
const info = computed(() => created.value || database)
let active = true
function clear() {
  active = false
  password.value = ''
}
onBeforeUnmount(clear)
function close() {
  if (busy.value && !transfer.value) return
  clear()
  emit('close')
}
async function copy() {
  try {
    await navigator.clipboard.writeText(password.value)
    copied.value = true
    copyFailed.value = false
  } catch {
    copyFailed.value = true
  }
}
async function submit() {
  if (busy.value || message.value || details) return
  error.value = ''
  let input = { database: selected.value }
  if (creating && !continuing) {
    nameError.value = nameProblem(name.value, true)
    ownerError.value = nameProblem(owner.value)
    if (!nameError.value && owner.value === applicationUser(name.value))
      ownerError.value = 'Choose an owner different from the application user.'
    if (nameError.value || ownerError.value) return
  } else if (adding && !continuing) {
    error.value = nameProblem(name.value)
    if (error.value) return
  }
  if (creating) input = { name: name.value, engine: engine.value, owner: owner.value }
  else if (!application && !importing && !exporting) input.name = name.value
  if (importing || file.value) {
    error.value = importProblem(file.value, database?.engine || engine.value)
    if (error.value) return
    input.file = file.value
  }
  if (adding) input.permission = permission.value
  busy.value = 'Saving…'
  try {
    const result = await props.model.submit(input, (text, current = 0, total = 0) => {
      if (!active) return
      phase.value = current
      phases.value = total
      busy.value = text
    })
    if (!active) return
    if (result.error) {
      if (!continuing && creating && result.field === 'name') nameError.value = result.error
      else if (!continuing && creating && result.field === 'owner') ownerError.value = result.error
      else error.value = result.error
    } else {
      message.value = result.message
      detail.value = result.detail
      created.value = result.created
      if (adding || action === 'database-user-password') password.value = result.password || ''
    }
  } catch {
    error.value = 'Could not read the result. Check Activity before trying again.'
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <Modal
    :open="true"
    :title="title"
    :transition="false"
    :dismissible="(!busy || transfer) && !password"
    :ui="{ overlay: 'ksShade', content: 'ksModal' }"
    @update:open="(open) => !open && close()"
  >
    <template #content>
      <div class="dialog dbDialog">
        <div class="between">
          <h2>{{ message || title }}</h2>
          <UButton v-if="!busy || transfer" variant="link" class="ic" aria-label="Close" @click="close"
            ><Icon name="x"
          /></UButton>
        </div>
        <p class="dbContext">
          {{ site.name
          }}<template v-if="!creating && !details && (!adding || message)"> · {{ selected }}</template>
        </p>
        <div v-if="busy" class="dbProgress" role="status">
          <div class="row"><Icon class="spin" name="loader" />{{ busy }}</div>
          <DatabaseProgress v-if="phases" :value="phase" :max="phases" :label="busy" />
          <small v-if="transfer"
            >You can close this window. Follow progress on the site’s Database page.</small
          >
        </div>
        <template v-else-if="inspecting">
          <dl>
            <div>
              <dt>User</dt>
              <dd>{{ user.name }}</dd>
            </div>
            <div>
              <dt>Permission</dt>
              <dd>{{ permissions[user.permission] }}</dd>
            </div>
            <div v-if="!user.system">
              <dt>Connection limit</dt>
              <dd>5 at a time</dd>
            </div>
          </dl>
          <p>
            {{
              access[user.permission] ||
              (user.permission === 'application'
                ? 'The site uses this account. Keelstead manages its password.'
                : 'Owns the tables and runs migrations.')
            }}
          </p>
          <div class="end"><UButton class="primary" variant="link" @click="close">Done</UButton></div>
        </template>
        <template v-else-if="message || details">
          <p v-if="detail" role="status">{{ detail }}</p>
          <template v-if="password">
            <p>
              Save the new password for <strong>{{ name }}</strong> now. It cannot be shown again.
            </p>
            <div class="dbPassword">
              <code>{{ password }}</code>
              <UButton variant="link" class="btn" @click="copy"
                ><Icon :name="copied ? 'check' : 'copy'" :size="15" />{{
                  copied ? 'Copied' : 'Copy'
                }}</UButton
              >
            </div>
            <small role="status">{{
              copyFailed
                ? 'Select the password and copy it manually.'
                : 'If you lose it, change the password again.'
            }}</small>
          </template>
          <template v-else-if="details || created">
            <div
              v-if="
                details &&
                model.connection?.database &&
                !info.removing &&
                info.status === 'ready' &&
                !site.protection
              "
              class="connectTabs"
            >
              <UButton class="btn" variant="link" :aria-pressed="!computer" @click="computer = false"
                >Application</UButton
              >
              <UButton class="btn" variant="link" :aria-pressed="computer" @click="computer = true"
                >Your computer</UButton
              >
            </div>
            <DatabaseConnect v-if="computer" :database="info" :connection="model.connection" />
            <template v-else>
              <dl>
                <div>
                  <dt>Database</dt>
                  <dd>{{ info.name }}{{ info.main ? ' · Main' : '' }}</dd>
                </div>
                <div>
                  <dt>Engine</dt>
                  <dd>{{ engines[info.engine] }}</dd>
                </div>
                <div>
                  <dt>Owner</dt>
                  <dd>{{ info.owner }}</dd>
                </div>
                <div>
                  <dt>Application user</dt>
                  <dd>{{ info.users.find((u) => u.permission === 'application')?.name }}</dd>
                </div>
                <div>
                  <dt>Connection</dt>
                  <dd>Private socket</dd>
                </div>
              </dl>
              <template v-if="info.removing">
                <p class="caution">
                  Removal is unfinished. You can’t change variables, retire this site or back up the site or
                  server yet. Run this command in the terminal to finish removing the database.
                </p>
                <CopyCommand :command="'keelstead database remove ' + site.name + ' ' + info.name" />
              </template>
              <template v-else>
                <p><strong>Connection variables</strong></p>
                <div class="dbNames">
                  <code v-for="key in info.variables" :key="key">{{ key }}</code>
                </div>
                <small v-if="!info.applied"
                  >{{ site.stopped ? 'Start' : 'Restart' }} the site to use the new variables.</small
                >
              </template>
            </template>
          </template>
          <p v-else-if="adding || action === 'database-user-password'">
            The password is no longer available. Change it again to get a new one.
          </p>
          <div class="end">
            <UButton class="primary" variant="link" @click="close">Done</UButton>
          </div>
        </template>
        <form v-else autocomplete="off" @submit.prevent="submit">
          <template v-if="importing">
            <DatabaseFile v-model="file" :engine="database.engine" />
            <p class="caution">
              {{
                site.stopped
                  ? 'The site stays stopped.'
                  : 'The site stops during import and starts again afterwards.'
              }}
              Workers and scheduled tasks must finish. Connections to this database close, including those
              through SSH.
            </p>
            <small
              >We verify a backup first. The file adds data and can replace or drop tables if its commands say
              so. If import fails, we restore the backup.</small
            >
          </template>
          <template v-else-if="exporting">
            <p>
              Prepare a checked SQL copy of <strong>{{ database.name }}</strong> for download. The site stays
              online.
            </p>
            <small
              >Keep the download private. The server deletes its copy after download or one hour, whichever
              comes first.</small
            >
            <small v-if="model.sample">Design review downloads a small example file.</small>
          </template>
          <template v-else-if="creating && continuing">
            <p>Finish creating this database with the original settings.</p>
            <dl>
              <div>
                <dt>Database name</dt>
                <dd>{{ name }}</dd>
              </div>
              <div>
                <dt>Engine</dt>
                <dd>{{ engines[database.engine] }}</dd>
              </div>
              <div>
                <dt>Owner</dt>
                <dd>{{ owner }}</dd>
              </div>
            </dl>
          </template>
          <template v-else-if="creating">
            <label
              >Database name<UInput
                v-model="name"
                :aria-invalid="!!nameError"
                :aria-describedby="nameError ? 'db-name-error' : undefined"
                class="controlField"
                variant="none"
                required
                placeholder="analytics"
                autocapitalize="off"
                spellcheck="false"
            /></label>
            <small v-if="nameError" id="db-name-error" class="red" role="alert">{{ nameError }}</small>
            <DatabaseEngine v-model="engine" label="Engine" :mysql="model.mysql" />
            <label
              >Owner<UInput
                v-model="owner"
                :aria-invalid="!!ownerError"
                :aria-describedby="ownerError ? 'db-owner-error' : undefined"
                class="controlField"
                variant="none"
                required
                placeholder="analytics_owner"
                autocapitalize="off"
                spellcheck="false"
            /></label>
            <small v-if="ownerError" id="db-owner-error" class="red" role="alert">{{ ownerError }}</small>
            <small
              >The owner runs migrations. The site connects as
              {{ name ? applicationUser(name) : 'a separate user' }}.</small
            >
            <DatabaseFile v-model="file" :engine="engine" optional :disabled="model.files === false" />
            <small v-if="file"
              >This import leaves the site running. If it fails, only the new database is removed.</small
            >
            <p>
              {{ site.db.length ? 'The main database stays the same.' : 'This will be the main database.' }}
              Restart after creation to use the connection.
            </p>
          </template>
          <template v-else-if="adding && continuing">
            <p>
              Finish adding <strong>{{ name }}</strong> to {{ selected }} with the original permission.
            </p>
            <dl>
              <div>
                <dt>Permission</dt>
                <dd>{{ permissions[permission] }}</dd>
              </div>
            </dl>
          </template>
          <template v-else-if="adding">
            <FlowSelect v-model="selected" label="Database" :items="choices" />
            <label
              >Username<UInput
                v-model="name"
                class="controlField"
                variant="none"
                required
                placeholder="report_reader"
                autocapitalize="off"
                spellcheck="false"
            /></label>
            <FlowSelect
              v-model="permission"
              label="Permission"
              :items="Object.keys(access).map((value) => ({ value, label: permissions[value] }))"
            />
            <small>{{ access[permission] }}</small>
          </template>
          <p v-else-if="removing">
            {{ continuing ? 'Finish removing' : 'Remove' }} <strong>{{ name }}</strong> and close their open
            connections? The database and its tables stay in place.
          </p>
          <template v-else-if="application">
            <p v-if="continuing">
              The previous change stopped before it finished. Continue to complete the switch.
            </p>
            <p>
              The site restarts twice to change the password for <strong>{{ name }}</strong> while it stays
              online. Keelstead manages this password and never shows it.
            </p>
          </template>
          <p v-else>
            The old password for <strong>{{ name }}</strong> will stop working. Open connections will close.
            Update any tools that use it.
          </p>
          <p v-if="adding || action === 'database-user-password'">The new password will be shown once.</p>
          <small v-if="model.sample && (importing || file)"
            >Design review uses only the file name and size.</small
          >
          <slot v-if="requires.includes('password')" name="password" />
          <p v-if="error" role="alert" class="red">{{ error }}</p>
          <div class="end">
            <UButton class="btn" variant="link" type="button" @click="close">Cancel</UButton>
            <UButton
              class="primary"
              variant="link"
              type="submit"
              :disabled="(importing || !!file) && !!importProblem(file, database?.engine || engine)"
              :class="{ danger: removing }"
              >{{ submitLabel }}</UButton
            >
          </div>
        </form>
      </div>
    </template>
  </Modal>
</template>

<style scoped>
.dbDialog {
  overflow-wrap: anywhere;
}
.dbDialog .dbContext {
  color: var(--blue);
  margin-top: 4px;
}
.dbDialog :deep(small) {
  display: block;
  margin-top: 8px;
  font-size: 13px;
  color: var(--sub);
}
.dbProgress,
.dbPassword,
.dbNames {
  margin-top: 14px;
}
.dbPassword {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px;
  border-radius: 10px;
  background: var(--hover);
}
.dbDialog code {
  color: var(--ink);
  margin: 0;
  line-height: 1.5;
}
.dbPassword code {
  background: transparent;
  padding: 0;
  flex: 1;
  min-width: 0;
  user-select: all;
}
.dbNames {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.dbNames code {
  font-size: 12px;
  padding: 4px 7px;
  border-radius: 5px;
  background: var(--hover);
}
.dbDialog .caution {
  border-left: 3px solid var(--alert);
  padding: 10px 14px;
  background: var(--hover);
  color: var(--ink);
}
.dbDialog > .end {
  position: sticky;
  bottom: 0;
  background: var(--paper);
  padding-block: 12px;
  margin-bottom: -12px;
}
.dbDialog :deep(small.red) {
  color: var(--red);
}
.connectTabs {
  display: flex;
  gap: 8px;
  margin: 16px 0;
  flex-wrap: wrap;
}
.connectTabs [aria-pressed='true'] {
  color: var(--blue);
  border-color: var(--blue);
}
.dbDialog :deep(dl > div) {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 9px 0;
  border-bottom: 1px solid var(--line);
}
.dbDialog :deep(dd) {
  text-align: right;
}
.dbDialog :deep(dt) {
  color: var(--sub);
}
</style>
