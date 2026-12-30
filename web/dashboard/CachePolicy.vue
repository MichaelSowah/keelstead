<script setup>
import { computed, ref } from 'vue'
import CommandInput from './CommandInput.vue'
import TaskDialog from './TaskDialog.vue'
import { lineError } from './commands.js'
import { submitted } from './access.js'
import LockNotice from './LockNotice.vue'
import OperatorFields from './OperatorFields.vue'
const props = defineProps({ model: Object, sample: Boolean })
const emit = defineEmits(['save', 'purge', 'reset'])
const mode = ref(''),
  draft = ref(null),
  paths = ref('')
const choices = ['Off', '1 hour', '1 day', '1 week', '1 month', '1 year']
const hasCommand = computed(
  () =>
    props.model?.container && props.model.saved?.engine === 'Application' && !!props.model.saved.command?.text
)
const excluded = computed(() =>
  paths.value
    .split('\n')
    .map((x) => x.trim())
    .filter(Boolean)
)
const invalid = computed(() =>
  excluded.value.some((x) => !x.startsWith('/') || /[\s?#]/.test(x))
    ? 'Start each path with / and leave out spaces, queries and fragments.'
    : ''
)
const badCommand = computed(() => draft.value?.engine === 'Application' && lineError(draft.value.command, 30))
// The server asks for the password before it runs a new or changed command.
const password = computed(() => {
  const old = props.model?.known,
    now = draft.value?.command
  return (
    draft.value?.engine === 'Application' &&
    (props.model.asks || props.model.approved === false || old?.text !== now.text || old?.limit !== now.limit)
  )
})
function open(name, add = false) {
  emit('reset')
  mode.value = name
  draft.value = { ...props.model.saved, command: { ...props.model.saved.command } }
  if (add) draft.value.engine = 'Application'
  paths.value = draft.value.excluded.join('\n')
}
function send(e) {
  if (mode.value === 'Purge cache') emit('purge', { scope: 'all' })
  else emit('save', { ...draft.value, excluded: excluded.value, ...submitted(e) })
}
</script>
<template>
  <div class="pad">
    <div class="between wrap">
      <h3>Cache policy</h3>
      <div class="row wrap">
        <UButton
          variant="link"
          class="btn"
          :disabled="!model?.saved || model.loading || !!model.locked"
          @click="open('Edit cache policy')"
          >Edit</UButton
        >
        <UButton
          variant="link"
          class="btn"
          :disabled="!model?.saved || model.loading || !!model.locked"
          @click="open('Purge cache')"
          >Purge cache</UButton
        >
      </div>
    </div>
    <LockNotice :model="model" />
    <p v-if="!model">Not connected yet</p>
    <p v-else-if="model.loading" role="status">Reading cache policy…</p>
    <p v-else-if="model.readError" class="red">{{ model.readError }}</p>
    <dl v-else-if="model.saved">
      <div>
        <dt>Engine</dt>
        <dd>{{ model.saved.engine }}</dd>
      </div>
      <div>
        <dt>Lifetime</dt>
        <dd>{{ model.saved.lifetime }}</dd>
      </div>
      <div>
        <dt>Excluded paths</dt>
        <dd>{{ model.saved.excluded.join(', ') || 'None' }}</dd>
      </div>
      <div>
        <dt>Clear command</dt>
        <dd>{{ hasCommand ? model.saved.command.text : 'None' }}</dd>
      </div>
    </dl>
    <p v-if="hasCommand && model.approved === false" class="banner">
      Save this command again with your password before it runs.
    </p>
    <p v-if="model?.staging">A staging copy always tells browsers not to store responses.</p>
    <p class="taskHint">Varnish and Redis · Later than v0.4.</p>
    <TaskDialog
      v-if="mode"
      :title="mode"
      :submit="mode === 'Purge cache' ? (hasCommand ? 'Purge cache' : '') : 'Save changes'"
      :disabled="mode !== 'Purge cache' && (!!invalid || !!badCommand)"
      :busy="model.busy"
      :error="model.error"
      :done="model.done"
      @close="mode = ''"
      @submit="send"
    >
      <template #result>
        <pre v-if="model.output">{{ model.output }}</pre>
      </template>
      <template v-if="mode === 'Purge cache'">
        <label class="taskField"
          >Scope<select class="taskInput">
            <option>All entries</option>
            <option disabled>URL</option>
            <option disabled>Tag</option></select
          ><small>URL and Tag · Not connected yet</small></label
        >
        <p>Does not empty your visitors' browsers or Cloudflare.</p>
        <pre v-if="hasCommand">{{ model.saved.command.text }}</pre>
        <p v-else-if="!model.container">This site has no application container to run a clear command.</p>
        <UButton v-else variant="link" class="link" @click="open('Edit cache policy', true)"
          >Add a clear command</UButton
        >
        <pre v-if="model.output" role="status">{{ model.output }}</pre>
      </template>
      <template v-else>
        <label class="taskField"
          >Engine<select v-model="draft.engine" class="taskInput">
            <option>Disabled</option>
            <option :disabled="!model.container">Application</option>
            <option disabled>Varnish</option>
            <option disabled>Redis</option>
          </select>
          <small
            >Application clears the site's own cache with the command below. Varnish and Redis · Later than
            v0.4.</small
          ></label
        >
        <label class="taskField"
          >Lifetime<select class="taskInput" v-model="draft.lifetime">
            <option v-for="c in choices" :key="c">{{ c }}</option></select
          ><small>For images, styles, scripts and fonts.</small></label
        >
        <label class="taskField"
          >Excluded paths<textarea
            class="taskInput"
            rows="3"
            v-model="paths"
            placeholder="/private"
          ></textarea
          ><small>One path per line.</small
          ><small class="red" role="alert" v-if="invalid">{{ invalid }}</small></label
        >
        <div class="taskGrid">
          <label v-for="field in ['Excluded parameters', 'Tag prefix']" :key="field" class="taskField"
            >{{ field }}<input class="taskInput" disabled placeholder="Varnish · Not connected yet"
          /></label>
        </div>
        <CommandInput
          v-if="draft.engine === 'Application'"
          label="Clear command"
          :max="30"
          v-model="draft.command"
        />
        <p>Saving changes the policy. The command runs only when you purge the cache.</p>
        <OperatorFields v-if="password" :sample="sample" />
      </template>
    </TaskDialog>
  </div>
</template>
<style scoped>
pre,
dd {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
pre {
  padding: 12px;
  background: var(--hover);
  border-radius: 9px;
}
</style>
