<script setup>
import { computed, ref, watch } from 'vue'
import LockNotice from './LockNotice.vue'
import TaskDialog from './TaskDialog.vue'
import OperatorFields from './OperatorFields.vue'
import { submitted } from './access.js'
import { fileSize, folderErrors, folderProblem, folderRefusal } from './project.js'
const props = defineProps({
  modelValue: Array,
  root: String,
  type: Number,
  start: [String, Array],
  known: Object,
  settings: Boolean,
  model: Object,
  sample: Boolean
})
const emit = defineEmits(['update:modelValue', 'save', 'deleteData', 'close'])
const editing = ref(null),
  removing = ref(null)
const rows = computed(() => editing.value || props.modelValue || [])
const showPhpExamples = computed(() => ![1,6].includes(props.type))
const problem = r => folderProblem(r, rows.value, props.root, props.known, props.start, props.type)
const error = computed(() => {
  const code = props.model?.error
  return folderErrors[code] || folderRefusal(code, props.type) || code
})
const invalid = computed(() => rows.value.some(problem))
function set(value) {
  if (props.settings) editing.value = value
  else emit('update:modelValue', value)
}
function change(i, data) {
  set(rows.value.map((r, j) => (j === i ? { ...r, ...data } : r)))
}
function add() {
  set([...rows.value, { path: '', kind: 'kept', leaveOut: [], bytes: 0, used: true }])
}
function askDelete(row) {
  emit('close')
  removing.value = row
}
function close() {
  removing.value = null
  editing.value = null
  emit('close')
}
function remove(e) {
  emit('deleteData', { path: removing.value.path, ...submitted(e) })
}
watch(
  () => props.model?.done,
  (done) => {
    if (done) editing.value = null
  }
)
</script>
<template>
  <div class="folders taskGap">
    <!-- Add site shows it with the files. -->
    <LockNotice v-if="settings" :model="model"/>
    <fieldset :disabled="!!model?.locked">
    <div class="taskRow">
      <strong>Writable folders</strong>
      <UButton
        v-if="settings && !editing"
        class="btn smallbtn"
        variant="link"
        :disabled="!model || model.loading"
        @click="emit('close');set([...rows])"
        >Edit{{ model ? '' : ' · Not connected yet' }}</UButton
      >
    </div>
    <p v-if="!model && settings" class="taskHint">Available for PHP sites from files.</p>
    <p v-else-if="model?.loading">Reading folders…</p>
    <template v-else>
      <p class="taskHint">Everything else in the project is read-only.</p>
      <p v-if="!rows.length" class="taskHint">No writable folders.</p>
      <div class="taskTable" v-else>
        <table>
          <thead>
            <tr>
              <th>Folder</th>
              <th>Kind</th>
              <th>Size</th>
              <th />
            </tr>
          </thead>
          <tbody>
            <template v-for="(r, i) in rows" :key="i">
              <tr>
                <td data-label="Folder">
                  <input
                    v-if="editing || !settings"
                    :aria-label="'Folder ' + (i + 1)"
                    class="taskInput"
                    :value="r.path"
                    :placeholder="type===6?'media':'storage'"
                    @input="change(i, { path: $event.target.value })"
                  /><code v-else>{{ r.path }}</code>
                  <p v-if="r.path && problem(r)" class="red" role="alert">
                    {{ folderErrors[problem(r)] }}
                  </p>
                </td>
                <td data-label="Kind">
                  <select
                    v-if="editing || !settings"
                    class="taskInput"
                    :aria-label="'Folder kind ' + (i + 1)"
                    :value="r.kind"
                    @change="change(i, { kind: $event.target.value, leaveOut: [] })"
                  >
                    <option value="kept">Kept</option>
                    <option value="version">New for each version</option>
                  </select>
                  <span v-else>{{ r.kind === 'kept' ? 'Kept' : 'New for each version' }}</span>
                </td>
                <td data-label="Size">{{ fileSize(r.bytes) }}</td>
                <td>
                  <UButton
                    v-if="editing || !settings"
                    variant="link"
                    class="link red"
                    :aria-label="'Remove folder ' + (i + 1)"
                    @click="set(rows.filter((x) => x !== r))"
                    >Remove</UButton
                  >
                </td>
              </tr>
              <tr>
                <td colspan="4">
                  <template v-if="r.kind === 'kept'">
                    <small>Stays the same for all versions. In backups.<template v-if="showPhpExamples"> Example: storage</template><template v-else-if="type===6"> Example: media</template></small>
                    <label class="taskField" v-if="editing || !settings"
                      >Leave out of backups<input
                        class="taskInput"
                        :value="r.leaveOut?.join(',')"
                        placeholder="logs,framework/sessions"
                        @input="
                          change(i, {
                            leaveOut: $event.target.value
                              ? $event.target.value.split(',').map((v) => v.trim())
                              : []
                          })
                        "
                      /><small>Separate subfolders with commas.</small></label
                    >
                    <small v-else-if="r.leaveOut?.length"
                      >Leave out of backups · {{ r.leaveOut.join(', ') }}</small
                    >
                    <p v-if="showPhpExamples && (r.public || root === '.' || r.path.startsWith(root + '/'))" class="banner">
                      Visitors can see these files. PHP files in it never run.
                    </p> </template
                  ><small v-else
                    >Starts fresh with each version and each change of variables. Not in backups.<template v-if="showPhpExamples"> Example: bootstrap/cache</template><template v-else-if="type===6"> Example: staticfiles</template></small
                  >
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>
      <div class="taskRow taskGap" v-if="editing || !settings">
        <UButton class="btn" variant="link" :disabled="rows.length >= 8 || model?.busy" @click="add"
          >Add folder</UButton
        ><small>{{ rows.length }} of 8</small>
      </div>
      <template v-if="settings">
        <p class="taskHint taskGap">
          Used with the next deployment. Removing a kept folder leaves its data on the server.
        </p>
        <div v-if="editing" class="taskRow taskGap">
          <UButton
            class="primary"
            variant="link"
            :loading="model.busy"
            :disabled="invalid || model.busy"
            @click="emit('save', rows)"
            >Confirm changes</UButton
          ><UButton variant="link" class="btn" :disabled="model.busy" @click="close">Cancel</UButton>
        </div>
        <p v-if="model.error && !removing" role="alert" class="red">
          {{ error }}
        </p>
        <p v-if="model.done && !removing && !editing" role="status">{{ model.done }}</p>
        <div v-for="r in model.unused" class="taskRow taskGap">
          <strong>{{ r.path }}</strong> No longer used · {{ fileSize(r.bytes)
          }}<UButton
            variant="link"
            class="link red"
            :disabled="!!editing"
            @click="askDelete(r)"
            >Delete data</UButton
          >
        </div>
        <TaskDialog
          v-if="removing"
          title="Delete folder data?"
          danger
          submit="Delete data"
          :busy="model.busy"
          :disabled="!!model.locked" :done="model.done"
          :error="error"
          @close="close"
          @submit="remove"
        >
          Everything in <strong>{{ removing.path }}</strong> ({{ fileSize(removing.bytes) }}) will be
          permanently deleted.
          <OperatorFields :sample="sample" />
        </TaskDialog>
      </template>
    </template>
    </fieldset>
  </div>
</template>
<style scoped>
.folders {
  min-width: 0;
  overflow-wrap: anywhere;
}
.folders .taskTable td[colspan] {
  display: table-cell;
  text-align: left;
}
.folders small {
  display: block;
  color: var(--sub);
}
.folders .taskInput {
  min-width: 0;
  padding: 7px;
}
.folders select {
  max-width: 190px;
}
.folders table {
  width: 100%;
}
</style>
