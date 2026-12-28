<script setup>
import LockNotice from './LockNotice.vue'
import { utcTime } from './project.js'
import TaskDialog from './TaskDialog.vue'
import OperatorFields from './OperatorFields.vue'
import { submitted, digits, validCode, codeMessage } from './access.js'
import { computed, ref, watch } from 'vue'
const props = defineProps({
  model: Object,
  dialog: Object,
  enabled: Boolean,
  sample: Boolean,
  panels: Boolean
})
const emit = defineEmits(['open', 'close', 'submit', 'enable'])
const owner = ref(''),
  host = ref(''),
  username = ref('')
const only = ref(false),
  fieldError = ref('')
const github = computed(() => props.dialog?.kind === 'github')
// Without two-factor login an entry can only be removed.
const allowed = computed(() => props.enabled || props.dialog?.action === 'remove')
const refusal = computed(
  () =>
    ({
      pending_approval: 'The organization has not approved this token yet.',
      token_refused: 'This token could not be verified.',
      name_taken: 'An entry already exists. Replace it instead.'
    })[props.dialog?.error] ||
    codeMessage(props.dialog?.error, props.dialog?.seconds, props.dialog?.serverTime)
)
watch(
  () => props.dialog && [props.dialog.kind, props.dialog.action, props.dialog.row?.id].join(':'),
  () => {
    const d = props.dialog
    owner.value = d?.row?.owner || d?.name || ''
    host.value = d?.row?.host || d?.name || ''
    username.value = d?.row?.username || ''
    only.value = !!(d?.onlyHost ?? d?.only)
    fieldError.value = ''
  },
  { immediate: true }
)
function send(e) {
  const d = props.dialog
  if (d.locked || d.busy || !allowed.value) return
  const code = e.currentTarget.elements.code
  if (code && !validCode(digits(code.value))) {
    fieldError.value = 'Enter the six digits from your authenticator.'
    return
  }
  fieldError.value = ''
  const data = submitted(e)
  if (!github.value && only.value && d.action !== 'remove') Object.assign(data, { onlyHost: true })
  emit('submit', d.kind, d.action, { id: d.row?.id, ...data })
}
</script>
<template>
  <template v-if="panels">
    <section v-for="kind in ['github', 'composer']" class="card pad bottom" :key="kind">
      <div class="between wrap">
        <h2>{{ kind === 'github' ? 'GitHub' : 'Composer packages' }}</h2>
        <UButton
          class="btn smallbtn"
          variant="link"
          :disabled="!model || !enabled || model.loading || !!model.locked"
          @click="emit('open', kind)"
          >{{ kind === 'github' ? 'Add GitHub token' : 'Add secret'
          }}{{ !model ? ' · Not connected yet' : '' }}</UButton
        >
      </div>
      <LockNotice v-if="kind === 'github'" :model="model" />
      <p v-if="model?.loading">Reading access secrets…</p>
      <p v-else-if="model?.error" class="red" role="alert">{{ model.error }}</p>
      <template v-else-if="model">
        <p v-if="!enabled" class="banner taskGap">
          Turn on two-factor login first.
          <UButton variant="link" class="link" @click="emit('enable')">Turn on</UButton>
        </p>
        <p v-if="!model[kind]?.length" class="taskHint taskGap">No access secrets saved.</p>
        <div v-else class="taskTable taskGap">
          <table>
            <thead>
              <tr>
                <th>{{ kind === 'github' ? 'Owner' : 'Host' }}</th>
                <th>Added</th>
                <th>Last check</th>
                <th>Used by</th>
                <th />
              </tr>
            </thead>
            <tbody>
              <tr v-for="r in model[kind]" :key="r.id">
                <td :data-label="kind === 'github' ? 'Owner' : 'Host'">
                  {{ r.owner || r.host }}<small v-if="r.onlyHost"> · Downloads only</small>
                </td>
                <td data-label="Added">{{ r.createdAt.slice(0, 10) }}</td>
                <td data-label="Last check">{{ utcTime(r.lastCheck) || 'Never' }}</td>
                <td data-label="Used by">{{ r.sites.join(', ') || 'No sites' }}</td>
                <td class="end">
                  <UButton
                    v-for="a in ['Replace', 'Remove']"
                    class="link"
                    variant="link"
                    :disabled="(!enabled && a === 'Replace') || !!model.locked"
                    @click="emit('open', kind, '', false, a.toLowerCase(), r)"
                    >{{ a }}</UButton
                  >
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
    </section>
  </template>
  <TaskDialog
    v-if="dialog"
    :title="
      (dialog.action === 'add' ? 'Add' : dialog.action === 'remove' ? 'Remove' : 'Replace') +
      (github ? ' GitHub token' : ' Composer secret')
    "
    :submit="!allowed ? '' : dialog.action === 'remove' ? 'Remove' : 'Check and save'"
    :disabled="!!dialog.locked"
    :busy="dialog.busy"
    :done="dialog.done"
    :error="fieldError || refusal"
    @submit="send"
    @close="emit('close')"
  >
    <LockNotice :model="dialog" />
    <fieldset :disabled="dialog.busy || !!dialog.locked">
      <template v-if="!allowed"
        >Turn on two-factor login first.
        <UButton class="link" variant="link" @click="emit('enable')">Turn on</UButton></template
      >
      <template v-else>
        <p v-if="dialog.action === 'remove'">
          Remove access to {{ dialog.row.owner || dialog.row.host }}? Future deployments may fail.
          {{ dialog.row.sites.join(', ') }}
        </p>
        <template v-else>
          <template v-if="github">
            <label class="taskField"
              >Owner<input
                class="taskInput"
                name="owner"
                required
                pattern="[a-zA-Z0-9\-]+"
                v-model="owner"
                :readonly="!!dialog.row"
            /></label>
            <p class="taskHint">
              Create a fine-grained token with "Contents: read-only". It does not work for repositories where
              you are an outside collaborator. An organization may have to approve it.
            </p>
          </template>
          <template v-else>
            <label class="taskField"
              >Host<input
                class="taskInput"
                required
                name="host"
                pattern="[a-zA-Z0-9.\-]+"
                placeholder="repo.example.com"
                v-model="host"
                :readonly="!!dialog.row"
            /></label>
            <UCheckbox class="taskGap" label="Only allow downloads from this host" v-model="only" />
            <label v-show="!only" class="taskField"
              >User name (optional)<input
                name="username"
                class="taskInput"
                v-model="username"
                :disabled="only"
            /></label>
          </template>
          <label v-show="!only" class="taskField"
            >Token<input
              name="token"
              :disabled="only"
              type="password"
              autocomplete="new-password"
              class="taskInput"
              required
          /></label>
        </template>
        <OperatorFields :sample="sample" :code="enabled" />
      </template>
    </fieldset>
  </TaskDialog>
</template>
