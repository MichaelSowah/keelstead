<script setup>
import { computed, ref } from 'vue'
import { line, lineError } from './commands.js'
import { submitted } from './access.js'
import TaskDialog from './TaskDialog.vue'
import CommandInput from './CommandInput.vue'
import OperatorFields from './OperatorFields.vue'
const props = defineProps({ model: Object, sample: Boolean })
const emit = defineEmits(['save', 'close'])
const worker = props.model.row
const group = ref(worker?.Group || ''),
  replicas = ref(+(worker?.Replicas || 1)),
  drainSeconds = ref(+(worker?.Timeout || 15)),
  queues = ref(worker?.queues || '')
const template = ref(worker?.definitionId || (worker ? 'own' : 'app-worker-v1'))
const command = ref(line(worker?.hidden ? '' : worker?.Command || ''))
const own = computed(() => template.value === 'own')
const laravel = computed(() => template.value === 'laravel-queue-v1')
const valid = (n) => /^[a-z0-9](?:[a-z0-9-]{0,30}[a-z0-9])?$/.test(n)
const badQueues = computed(
  () =>
    laravel.value &&
    queues.value &&
    (queues.value.split(',').length > 4 || !queues.value.split(',').every(valid))
)
function save(e) {
  emit('save', {
    group: group.value,
    replicas: replicas.value,
    drainSeconds: drainSeconds.value,
    definitionId: template.value,
    ...(own.value ? { command: command.value } : laravel.value ? { queues: queues.value } : {}),
    ...submitted(e)
  })
}
</script>
<template>
  <TaskDialog
    :title="worker ? 'Edit worker group' : 'New group'"
    :submit="worker ? 'Save changes' : 'Create group'"
    :error="model.error"
    :done="model.done"
    :busy="model.busy"
    :disabled="!valid(group) || !!badQueues || (own && (!!model.ownNote || !!lineError(command)))"
    @submit="save"
    @close="emit('close')"
  >
    <label class="taskField"
      >Group<input class="taskInput" v-model="group" :readonly="!!worker" required
    /></label>
    <small v-if="group && !valid(group)" class="red"
      >Use up to 32 lowercase letters, digits and internal hyphens.</small
    >
    <label class="taskField"
      >Command<select class="taskInput" v-model="template">
        <option value="app-worker-v1">Application worker</option>
        <option value="laravel-queue-v1">Laravel queue worker</option>
        <option value="own" :disabled="!!model.ownNote">Own command</option>
      </select></label
    >
    <small v-if="model.ownNote">Own command · {{ model.ownNote }}</small>
    <p v-if="worker?.hidden">Hidden · Saved in the terminal. Save it again to show it here.</p>
    <template v-if="laravel">
      <label class="taskField"
        >Queues in priority order<input class="taskInput" v-model="queues" placeholder="high,default"
      /></label>
      <small :class="{ red: badQueues }"
        >Leave blank for the Laravel default or enter up to four comma-separated names without spaces.
        Graceful shutdown requires PHP’s pcntl extension.</small
      >
    </template>
    <CommandInput v-if="own" label="Own command" v-model="command" :inspect="model.inspect" />
    <p v-else class="taskReview">
      <code>{{
        laravel ? 'php artisan queue:work' + (queues ? ' --queue=' + queues : '') : '/app/bin/worker ' + group
      }}</code>
    </p>
    <div class="taskGrid">
      <label
        >Replicas<input class="taskInput" type="number" min="1" max="32" v-model.number="replicas" required
      /></label>
      <label
        >Drain limit (seconds)<input
          class="taskInput"
          type="number"
          min="1"
          max="60"
          v-model.number="drainSeconds"
          required
      /></label>
    </div>
    <p v-if="worker">The old worker finishes, then the new one starts.</p>
    <template v-if="own">
      <small
        >There is no shell. Commands are stored as plain text. Put passwords in environment variables.</small
      >
      <OperatorFields :sample="sample" />
    </template>
  </TaskDialog>
</template>
