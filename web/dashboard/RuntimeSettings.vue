<script setup>
import {stopFirstNotice} from './docker.js'
import LockNotice from './LockNotice.vue'
import ProgramRuntime from './ProgramRuntime.vue'
import PhpSettings from './PhpSettings.vue'
import {phpLabels, memoryLine, phpValues} from './php.js'
import { ref, computed, watch } from 'vue'
import { followRows, neverOnline, savedValue, runtimeLabels, runtimeHelp, runtimeProblem, runtimeError, showValue } from './runtime.js'
const props = defineProps({
  stopFirst:Boolean, rows: Object,project:Object,version:String,
  program: Object, start: Object, sample:Boolean, php: Boolean, phpModel:Object,
  workers: Array,
  scheduler: Boolean,
  variables: Boolean,
  free: Number,
  loading: Boolean,
  busy: Boolean,
  error: [Object, String],
  done: String,
  blocked: String,
  extra: Array
})
const emit = defineEmits(['saveStart','resetStart','save', 'edit','version','savePhp','editPhp','routing'])
const editingPhp=ref(false)
const estimate=computed(()=>props.phpModel?.rows&&draft.value&&changed.value.includes('memory')?memoryLine(props.phpModel,phpValues(props.phpModel.rows),Number(draft.value.memory)):null)
const draft = ref(null)
watch(
  () => props.done,
  (done) => {
    if (done) draft.value = null
  }
)
watch(
  () => props.rows,
  (now, before) => {
    draft.value = followRows(draft.value, before, now)
  }
)
function edit() {
  emit('edit')
  draft.value = Object.fromEntries(Object.entries(props.rows).map(([k, r]) => [k, savedValue(r)]))
}
const changed = computed(() =>
  Object.entries(props.rows)
    .filter(([k, r]) => draft.value && r.editable && String(draft.value[k]) !== String(savedValue(r)))
    .map(([k]) => k)
)
// A restart also applies previously saved limits. Only send the edits made here.
const review = computed(() =>
  Object.keys(props.rows).filter((k) => changed.value.includes(k) || pending(props.rows[k]))
)
// Before the first version nothing runs that could restart.
const first = computed(() => neverOnline(props.rows))
const shown = (row) => (first.value ? row.saved : row.active)
function pending(row) {
  return !first.value && row.saved != null && String(row.saved) !== String(row.active)
}
const immediate = computed(() => !first.value && changed.value.some((k) => ['port', 'healthPath'].includes(k)))
const invalid = computed(
  () => !changed.value.length || changed.value.some((k) => runtimeProblem(k, draft.value[k], props.php))
)
const instances = computed(
  () => 1 + Number(!!props.scheduler) + (props.workers || []).reduce((n, x) => n + Number(x.Replicas), 0)
)
function save(restart) {
  if (props.busy || props.blocked || invalid.value || (!restart && immediate.value) || (restart && first.value)) return
  emit('save', {
    restart,
    ...Object.fromEntries(
      changed.value.map((k) => [k, k === 'healthPath' ? draft.value[k] : +draft.value[k]])
    )
  })
}
</script>
<template>
  <div class="runtimeForm">
    <p v-if="loading" role="status">Reading runtime settings…</p>
    <p v-else-if="!rows">Runtime settings unavailable.</p>
    <form v-else @submit.prevent="save(!first)">
      <div class="between">
        <h2>Runtime settings</h2>
        <UButton
          v-if="!draft"
          variant="link"
          class="btn"
          :disabled="editingPhp || !Object.values(rows).some((r) => r.editable)"
          @click="edit"
          ><Icon name="pencil" :size="16" />Edit</UButton
        >
      </div>
      <LockNotice :model="project"/>
      <dl>
        <div v-if="php">
          <dt>Engine</dt>
          <dd>FrankenPHP</dd>
        </div>
        <slot/>
        <ProgramRuntime v-if="program" :program="program" :project="project" :version="version" :state="start" :blocked="!!(draft||blocked||busy)"
          :sample="sample" @version="emit('version')" @reset="emit('resetStart')" @save="emit('saveStart',$event)" />
        <div v-for="(row, k) in rows" :key="k">
          <dt>
            {{ runtimeLabels[k]
            }}<small>{{
              !row.editable
                ? row.reason === 'set_by_image'
                  ? project ? 'Set by Keelstead' : 'Set by the image'
                  : row.hint || 'Fixed'
                : runtimeHelp[k]
            }}</small>
          </dt>
          <dd>
            <template v-if="draft && row.editable">
              <input
                :type="k === 'healthPath' ? 'text' : 'number'"
                class="taskInput"
                :aria-label="runtimeLabels[k]"
                v-model="draft[k]"
                :disabled="busy"
              />
              <span v-if="runtimeProblem(k, draft[k], php)" class="red" role="alert">{{
                runtimeProblem(k, draft[k], php)
              }}</span>
            </template>
            <template v-else>
              {{ shown(row) == null ? '—' : showValue(k, shown(row)) }}
              <small v-if="pending(row)"
                >{{ showValue(k, row.saved) }} · Saved · applies at the next restart</small
              >
            </template>
          </dd>
        </div>
        <div v-if="php"><dt>PHP version<small v-if="!project">Set by the image</small></dt><dd>{{ version||extra.find(([k])=>k==='PHP version')?.[1] }} <UButton class="link" variant="link" :disabled="!project||!!project.locked||!!draft||editingPhp" @click="emit('version')">Change PHP version</UButton></dd></div>
        <div v-for="[label, value] in extra.filter(([k])=>!php||k!=='PHP version'&&!Object.values(phpLabels).includes(k))" :key="label">
          <dt>{{ label }}<small v-if="php && !['Source', 'Uploads', 'Document root'].includes(label)">{{ project ? 'Set by Keelstead' : 'Set by the image' }}</small></dt>
          <dd>{{ value || '—' }}</dd>
        </div>
      </dl>
      <template v-if="draft">
        <div v-if="changed.length && !invalid" class="taskReview">
          <strong>Review changes</strong>
          <p v-for="key in review" :key="key">
            {{ runtimeLabels[key] }} ·
            <template v-if="String(draft[key]) === String(rows[key].active)">
              The saved change to {{ showValue(key, rows[key].saved) }} will be cancelled.
              {{ showValue(key, rows[key].active) }} stays in use.
            </template>
            <template v-else>
              {{ showValue(key, shown(rows[key])) }} → {{ showValue(key, draft[key]) }}
              <span v-if="!changed.includes(key)"> · Saved for the next restart</span>
            </template>
          </p>
          <p v-if="estimate" :class="estimate.over?'banner':'taskHint'">{{estimate.text}}</p>
          <p v-if="first">The first version uses these settings.</p>
          <p v-else-if="stopFirst">{{stopFirstNotice}}</p>
          <p v-else-if="rows.port.editable">
            The site restarts. Visitors stay on the old container until the new one is healthy.
          </p>
          <p v-else>The upstream must answer the new health check before the switch.</p>
          <p v-if="variables && !first">A restart also applies your saved variables.</p>
          <p v-if="!first && (workers?.length || scheduler)">
            Restarting ·
            {{
              [...workers.map((w) => w.Group + ' × ' + w.Replicas), ...(scheduler ? ['Scheduler'] : [])].join(
                ', '
              )
            }}
          </p>
          <p v-if="rows.memory.editable">
            Total {{ instances * draft.memory }} MiB across {{ instances }} containers<template v-if="free != null"> · {{ free }} MiB free</template>
          </p>
        </div>
        <p v-if="immediate" class="taskHint taskGap">A new port or health path needs a restart.</p>
        <p v-if="blocked" class="banner">{{ blocked }}</p>
        <p v-if="error" role="alert" class="red">{{ runtimeError(error) }}</p>
        <div class="taskRow taskGap">
          <UButton
            variant="link"
            type="submit"
            class="primary"
            :disabled="invalid || !!blocked || busy"
            :loading="busy"
            >{{ first ? 'Save' : 'Save and restart' }}</UButton
          >
          <UButton
            v-if="!first"
            variant="link"
            class="btn"
            :disabled="invalid || immediate || !!blocked || busy"
            @click="save(false)"
            >Save for later</UButton
          >
          <UButton variant="link" class="link" :disabled="busy" @click="draft = null">Cancel</UButton>
        </div>
      </template>
      <p v-if="done" class="taskReview" role="status">{{ done }}</p>
    </form>
    <PhpSettings v-if="php" :project="project" :model="phpModel" :extra="extra" :blocked="blocked||(draft||busy?'Finish editing the runtime first.':'')" @edit="emit('editPhp')" @editing="editingPhp=$event" @save="emit('savePhp',$event)" @routing="emit('routing')"/>
  </div>
</template>
