<script setup>
import {scheduleTime,scheduleStamp} from './team.js'
import { vFocusFirst } from './focusFirst.js'
import { computed, ref, watch } from 'vue'
import { estimate, passwordNeeded, formatSize, nextRun } from './retention.js'
import { submitted } from './access.js'
import LockNotice from './LockNotice.vue'
import TaskDialog from './TaskDialog.vue'
import OperatorFields from './OperatorFields.vue'
const props = defineProps({ model: Object, sample: Boolean })
const emit = defineEmits(['save', 'reset'])
const d = ref(null),
  removing = ref(false)
const original = computed(() => props.model.saved)
const hourly = computed(() => d.value?.frequency === 'Hourly')
const weekly = computed(() => d.value?.frequency === 'Weekly')
const stats = computed(() => props.model.stats)
// Without the free space the server saves nothing.
const cost = computed(() => stats.value && estimate(d.value, stats.value))
const password = computed(() => d.value && passwordNeeded(d.value, original.value))
const invalidMinute = computed(
  () => hourly.value && (!Number.isInteger(d.value.minute) || d.value.minute < 0 || d.value.minute > 59)
)
const invalid = computed(
  () =>
    (props.model.locked && (d.value.frequency !== 'Daily' || d.value.retention !== 0)) ||
    invalidMinute.value ||
    !cost.value ||
    (d.value.status === 'Enabled' && (cost.value.over || cost.value.space))
)
const retentionName = (n) => (n ? n + ' days' : 'Manual')
const timeOf = (row) =>
  row.frequency === 'Hourly'
    ? 'minute ' + row.minute
    : (row.frequency === 'Weekly' ? row.weekday + ' ' : '') + scheduleTime(row.time)
function edit(remove = false) {
  emit('reset')
  removing.value = remove
  d.value = remove
    ? null
    : {
        frequency: 'Daily',
        time: '',
        minute: '',
        weekday: 'Monday',
        retention: 0,
        destination: 'Local',
        status: 'Enabled',
        ...original.value
      }
}
watch(weekly, (yes) => {
  if (yes && d.value.retention === 7) d.value.retention = 14
})
watch(
  () => props.model.done,
  (done) => {
    if (done) d.value = null
  }
)
function send(e) {
  const values = submitted(e)
  if (!removing.value && invalid.value) return
  emit('save', removing.value ? { remove: true, ...values } : { ...d.value, ...values })
}
</script>
<template>
  <div class="pad">
    <p v-if="model.loading" role="status">Reading the schedule…</p>
    <p v-else-if="model.readError" role="alert" class="red">{{ model.readError }}</p>
    <template v-else>
      <LockNotice :model="model" />
      <div class="between wrap" v-if="!d">
        <div>
          <strong>{{ model.scope }}</strong>
          <p v-if="original">
            {{ original.frequency }} · {{ timeOf(original) }} · {{ original.destination==='Local'?'Only on this server':original.destination }} ·
            {{ retentionName(original.retention) }} · {{ original.status }}
          </p>
          <p v-else>No scheduled backups.</p>
          <p v-if="model.state && (model.state !== 'Off' || model.note)">
            <span class="badge">{{ model.state }}</span> {{ model.note }}
          </p>
          <small v-if="model.next || model.last">{{
            [model.next && 'Next run ' + scheduleStamp(model.next), model.last && 'Last run ' + model.last].filter(Boolean).join(' · ')
          }}</small>
        </div>
        <div class="row wrap">
          <UButton class="btn" variant="link" @click="edit()">{{
            original ? 'Edit' : 'New schedule'
          }}</UButton>
          <UButton class="link red" v-if="original" variant="link" @click="edit(true)">Remove</UButton>
        </div>
      </div>
      <p role="status" v-if="model.done && !removing">{{ model.done }}</p>
      <form
        v-if="d"
        v-focus-first
        @submit.prevent="send"
        @keydown.esc="!model.busy && (d = null)"
        autocomplete="off"
      >
        <h3>{{ model.scope }} · Backup schedule</h3>
        <fieldset :disabled="model.busy">
          <div class="taskGrid">
            <label class="taskField"
              >Frequency<select class="taskInput" v-model="d.frequency">
                <option :disabled="!!model.locked">Hourly</option>
                <option>Daily</option>
                <option :disabled="!!model.locked">Weekly</option>
              </select></label
            >
            <label v-if="weekly" class="taskField"
              >Day<select class="taskInput" v-model="d.weekday">
                <option
                  v-for="day in [
                    'Monday',
                    'Tuesday',
                    'Wednesday',
                    'Thursday',
                    'Friday',
                    'Saturday',
                    'Sunday'
                  ]"
                  :key="day"
                >
                  {{ day }}
                </option>
              </select></label
            >
            <label v-if="hourly" class="taskField"
              >Minute<input
                class="taskInput"
                type="number"
                v-model.number="d.minute"
                min="0"
                max="59"
                required
                aria-label="Minute"
              /><small v-if="invalidMinute" class="red">Enter a minute from 0 to 59.</small></label
            >
            <label v-else class="taskField"
              >Time (UTC)<input class="taskInput" type="time" aria-label="Time" required v-model="d.time"
            /><small>{{scheduleTime(d.time)}}</small></label>
            <label class="taskField"
              >Retention<select v-model="d.retention" class="taskInput" aria-label="Retention">
                <option
                  v-for="n in [0, 7, 14, 30, 90]"
                  :key="n"
                  :value="n"
                  :disabled="(!!model.locked && n !== 0) || (weekly && n === 7)"
                >
                  {{ retentionName(n) }}
                </option>
              </select>
              <small v-if="weekly">Weekly starts at 14 days.</small>
              <small v-if="hourly && d.retention">Keeps the last 24, then one for each day.</small></label
            >
            <label
              v-for="[field, options, title] in [
                ['destination', model.destinations.map(n=>({label:n==='Local'?'Only on this server':n,value:n})), 'Destination'],
                ['status', ['Enabled', 'Disabled'], 'Status']
              ]"
              :key="field"
              class="taskField"
              >{{ title }}
              <USelect
                class="ksSelect"
                v-model="d[field]"
                :items="options"
                :aria-label="title"
                :ui="{ content: 'ksChoices' }"
                ><template #trailing><Icon name="chevron-down" :size="15" /></template
              ></USelect>
            </label>
          </div>
          <div class="taskReview" aria-live="polite">
            <p v-if="!cost" class="red" role="alert">Could not read the free space. Refresh the page to try again.</p>
            <template v-else>
            <p v-if="cost.manual">Manual keeps every backup. The estimate includes the next run.</p>
            <p v-if="cost.bytes == null">The size is known after the first backup.</p>
            <p v-else>
              Last backup {{ formatSize(stats.lastBytes) }}. This keeps
              {{ cost.manual ? 'at least' : 'about' }} {{ cost.copies }}
              {{ cost.copies === 1 ? 'copy' : 'copies' }}, {{ formatSize(cost.bytes) }}. Free:
              {{ formatSize(stats.freeBytes) }}.
            </p>
            <p v-if="cost.space && d.status === 'Enabled'" class="red" role="alert">
              Too little space. One more copy is needed while a backup runs. Choose a shorter retention period or free space on the server.
            </p>
            <p v-if="cost.over && d.status === 'Enabled'" class="red" role="alert">
              Too many backups on the server. This needs {{ cost.total }} slots. The limit is
              {{ stats.capacity }}.
            </p>
            </template>
            <p>Only backups of this schedule are deleted. The newest two that passed a check always stay.</p>
            <p v-if="d.destination?.startsWith('Local + ')">
              Copies there are not deleted. Set an expiry rule at your provider.
            </p>
            <p v-if="d.status === 'Enabled' && nextRun(d)">Next run {{ scheduleStamp(nextRun(d)) }}.</p>
            <p v-if="d.status === 'Enabled'">A missed run may start when you save. All times are UTC.</p>
          </div>
          <OperatorFields v-if="password" :sample="sample" />
          <p role="alert" class="red" v-if="model.error">{{ model.error }}</p>
        </fieldset>
        <div class="end wrap">
          <UButton class="btn" variant="link" :disabled="model.busy" @click="d = null">Cancel</UButton>
          <UButton
            class="primary"
            type="submit"
            variant="link"
            :disabled="invalid || model.busy"
            :loading="model.busy"
            >Save changes</UButton
          >
        </div>
      </form>
      <TaskDialog
        v-if="removing"
        title="Remove schedule"
        :busy="model.busy"
        :error="model.error"
        :done="model.done"
        submit="Remove"
        danger
        @submit="send"
        @close="removing = false"
      >
        <p>Stop scheduled backups for {{ model.scope }}? Existing backups stay.</p>
        <OperatorFields :sample="sample" /> </TaskDialog
    ></template>
  </div>
</template>
<style scoped>
.taskGrid,
.taskReview {
  margin: 16px 0;
}
fieldset {
  min-width: 0;
}
</style>
