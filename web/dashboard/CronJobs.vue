<script setup>
import {scheduleStamp} from './team.js'
import { ref, computed } from 'vue'
import { line, lineError } from './commands.js'
import { schedules, nextRuns, fields, runLabel, reasonText } from './cron.js'
import { submitted } from './access.js'
import TaskDialog from './TaskDialog.vue'
import OperatorFields from './OperatorFields.vue'
import CommandInput from './CommandInput.vue'
import CopyCommand from './CopyCommand.vue'
const props = defineProps({ readOnly:Boolean, model: Object, scheduler: Boolean, paused: Boolean, sample: Boolean })
const emit = defineEmits(['action', 'close'])
const draft = ref(),
  kind = ref(''),
  custom = ref([])
const titles = { add: 'Add cron job', edit: 'Edit cron job', remove: 'Remove cron job', runs: 'Runs' }
const expression = computed(() => schedules[draft.value.template] || custom.value.join(' '))
const next = computed(() => nextRuns(expression.value))
// A list that is read again has new rows. The open runs stay the current ones.
const runs = computed(() => props.model.rows.find((r) => r.id === draft.value.id)?.runs || [])
const nameError = computed(() =>
  !draft.value.name.trim()
    ? 'Enter a job name.'
    : props.model.rows.some((r) => r.id !== draft.value.id && r.name === draft.value.name.trim())
      ? 'This name is already in use.'
      : ''
)
// A restore brings a job back switched off, until a person approves it.
const unapproved = 'Save it again with your password before it runs.'
const editing = computed(() => ['add', 'edit'].includes(kind.value))
function open(k, row) {
  emit('close')
  kind.value = k
  draft.value = row ? { ...row } : { template: 'Daily', name: '', on: true, command: line('', 60) }
  custom.value = (row?.expression || '0 0 * * *').split(' ')
  if (k === 'runs') emit('action', 'runs', { id: row.id })
}
function close() {
  kind.value = ''
  emit('close')
}
function send(e) {
  const { id, name, template, on, command } = draft.value
  emit('action', kind.value, {
    id,
    name: name.trim(),
    template,
    expression: expression.value,
    on,
    command,
    ...submitted(e)
  })
}
</script>
<template>
  <div class="pad">
    <UButton v-if="!model" disabled class="btn" variant="link" title="Not connected yet"
      >Add cron job · Not connected yet</UButton
    >
    <p v-else-if="model.loading" role="status">Loading cron jobs…</p>
    <template v-else>
      <p v-if="model.locked" class="banner" role="status">{{ model.locked }}</p>
      <p v-if="model.clockBackUntil" class="banner" role="status">The server’s clock went back. Jobs start again at {{ model.clockBackUntil }} UTC.</p>
      <div class="taskRow">
        <strong>All times are UTC.</strong><small>{{ model.rows.length }} of 20</small
        ><UButton
          class="btn"
          variant="link"
          :disabled="readOnly || model.busy || !!model.locked || model.rows.length >= 20"
          @click="open('add')"
          >Add cron job</UButton
        >
      </div>
      <p v-if="!kind && model.error" role="alert">{{ model.error }}</p>
      <p v-else-if="!kind && model.done" role="status">{{ model.done }}</p>
      <p class="taskHint taskGap" v-if="!model.rows.length">No cron jobs yet.</p>
      <div class="taskTable" v-else>
        <table>
          <thead>
            <tr>
              <th
                v-for="label in ['Name', 'Schedule', 'Command', 'Next run', 'Last run', 'Status', 'Actions']"
              >
                {{ label }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="j in model.rows" :key="j.id">
              <td data-label="Name">
                <strong>{{ j.name }}</strong>
              </td>
              <td data-label="Schedule">{{ j.template === 'Custom' ? j.expression : j.template }}</td>
              <td data-label="Command">
                <code>{{ j.command.text }}</code>
              </td>
              <td data-label="Next run">{{ j.on && !paused ? scheduleStamp(j.next?.[0]) : '—' }}</td>
              <td data-label="Last run">
                <template v-for="r in j.runs.slice(0, 1)"
                  >{{ r.start
                  }}<small
                    >{{ runLabel[r.state] }} · Exit {{ r.exitCode ?? '—' }} · {{ r.duration }}</small
                  ></template
                ><span v-if="!j.runs.length">—</span>
              </td>
              <td data-label="Status">
                {{
                  j.running
                    ? 'Running'
                    : j.waiting
                      ? 'Waiting'
                    : !j.on
                      ? 'Off'
                      : paused || j.paused
                        ? 'Paused during deployment'
                        : 'On'
                }}<small v-if="j.approved === false">{{ unapproved }}</small>
              </td>
              <td>
                <div class="taskRow">
                  <UButton
                    class="link"
                    variant="link"
                    :disabled="model.busy || !!j.waiting || (!j.running && (paused || j.paused || j.approved === false))"
                    :aria-label="(j.running ? 'Stop ' : 'Run now ') + j.name"
                    @click="emit('action', j.running ? 'stop' : 'run', { id: j.id })"
                    >{{ j.running ? 'Stop' : 'Run now' }}</UButton
                  >
                  <UButton class="link" variant="link" :aria-label="'Output ' + j.name" @click="open('runs', j)">Output</UButton>
                  <UButton class="link" variant="link" :disabled="readOnly || j.running" :aria-label="'Edit ' + j.name" @click="open('edit', j)"
                    >Edit</UButton
                  >
                  <UButton
                    class="link"
                    variant="link"
                    :disabled="readOnly || model.busy || (!j.on && j.approved === false)"
                    :title="!j.on && j.approved === false ? unapproved : undefined"
                    :aria-label="(j.on ? 'Turn off ' : 'Turn on ') + j.name"
                    @click="emit('action', j.on ? 'pause' : 'resume', { id: j.id })"
                    >{{ j.on ? 'Turn off' : 'Turn on' }}</UButton
                  >
                  <UButton class="link red" variant="link" :disabled="readOnly || j.running" :aria-label="'Remove ' + j.name" @click="open('remove', j)"
                    >Remove</UButton
                  >
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <TaskDialog
        v-if="kind"
        :title="titles[kind]"
        :busy="model.busy"
        :error="model.error"
        :done="model.done"
        :submit="
          kind === 'runs'
            ? ''
            : kind === 'remove'
              ? 'Remove'
              : kind === 'add'
                ? 'Add cron job'
                : 'Save changes'
        "
        :danger="kind === 'remove'"
        :disabled="editing && !!(nameError || next.error || lineError(draft.command, 1440))"
        @close="close"
        @submit="send"
      >
        <template v-if="editing">
          <label class="taskField">Name<input class="taskInput" v-model="draft.name" required /></label>
          <small class="red" v-if="draft.name && nameError">{{ nameError }}</small>
          <label class="taskField"
            >Schedule<select class="taskInput" v-model="draft.template">
              <option v-for="s in [...Object.keys(schedules), 'Custom']">{{ s }}</option>
            </select></label
          >
          <div class="taskGrid" v-if="draft.template === 'Custom'">
            <label v-for="(label, i) in fields"
              >{{ label }}<input class="taskInput" v-model="custom[i]" :aria-invalid="next.field === i"
            /></label>
          </div>
          <p class="red" v-if="next.error" role="alert">{{ next.error }}</p>
          <div v-else class="taskReview">
            Next three runs · All times are UTC.
            <div v-for="time in next.times">{{ scheduleStamp(time) }}</div>
          </div>
          <CommandInput label="Command" v-model="draft.command" :inspect="model.inspect" :max="1440" />
          <small>One command per line. There is no shell. Put passwords in environment variables.</small>
          <p class="banner" v-if="scheduler && draft.command.words.includes('schedule:run')">
            Your scheduled tasks would run twice.
          </p>
          <UCheckbox label="On" v-model="draft.on" />
          <OperatorFields :sample="sample" />
        </template>
        <p v-else-if="kind === 'remove'">Remove {{ draft.name }} and its run history?</p>
        <template v-else>
          <strong>{{ draft.name }} · Last 50 runs · UTC</strong>
          <p v-if="model.reading && runs.length < 2" role="status">Loading runs…</p>
          <p v-else-if="!runs.length">No runs yet.</p>
          <details class="taskLine" v-for="r in runs.slice(0, 50)">
            <summary>
              {{ r.start }} · {{ runLabel[r.state] }} · Exit {{ r.exitCode ?? '—' }} · {{ r.duration }}
            </summary>
            <p v-if="r.reason">{{ reasonText(r.reason) }}</p>
            <small v-if="r.outputCut">Only the last part is kept.</small>
            <CopyCommand v-if="r.output" :command="r.output" />
            <p v-else>No output.</p>
          </details>
        </template>
      </TaskDialog>
    </template>
  </div>
</template>
