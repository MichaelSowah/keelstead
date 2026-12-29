<script setup>
import { computed, ref, watch, nextTick } from 'vue'
import {
  exceedsRoute,
  phpLabels,
  phpValues,
  phpDisplay,
  phpProblem,
  directiveProblem,
  memoryLine,
  phpChanges
} from './php.js'
import LockNotice from './LockNotice.vue'
const props = defineProps({ model: Object, extra: Array, blocked: String, project: Object })
const emit = defineEmits(['save', 'routing', 'edit', 'editing'])
const form = ref(),
  draft = ref(null),
  list = ref(),
  opener = ref()
const rows = computed(() => props.model?.rows)
const values = computed(() => draft.value || phpValues(rows.value))
const memory = computed(() => memoryLine(props.model, values.value))
const changes = computed(() =>
  draft.value ? phpChanges(rows.value, phpValues(rows.value), draft.value) : []
)
const allowed = (name) => props.model.allowed.find((row) => row.name === name)
function problem(k) {
  const v = values.value
  if (k === 'directives') return v.directives.some((item) => itemError(item))
  if (k === 'postLimit' && v.postLimit < Number(v.uploadLimit) + 1)
    return 'Must be at least 1 MiB more than the upload limit.'
  return phpProblem(rows.value[k], v[k])
}
const itemError = (item) => directiveProblem(item, values.value.directives, props.model.allowed)
const invalid = computed(() => !changes.value.length || Object.keys(rows.value).some(problem))
function start() {
  emit('edit')
  draft.value = phpValues(rows.value)
  emit('editing', true)
  nextTick(() => form.value?.querySelector('input:enabled')?.focus())
}
function cancel() {
  draft.value = null
  emit('editing', false)
  nextTick(() => opener.value?.$el.focus())
}
watch(
  () => props.model?.done,
  (v) => {
    if (v && draft.value) cancel()
  }
)
function visibleProblem(item) {
  return item.name && item.value !== '' ? itemError(item) : ''
}
function choose(item) {
  const r = allowed(item.name)
  item.value = r?.kind === 'switch' ? true : r?.kind === 'choice' ? r.options[0] : ''
}
function add() {
  draft.value.directives.push({ name: '', value: '' })
  nextTick(() => list.value?.querySelector('.directive:last-of-type select')?.focus())
}
function save() {
  if (!props.model.locked && !props.blocked && !props.model.busy && !invalid.value) emit('save', draft.value)
}
</script>
<template>
  <section class="phpSettings taskLine">
    <LockNotice :model="model" />
    <div class="taskRow">
      <strong>PHP settings</strong>
      <UButton
        v-if="!draft"
        variant="link"
        ref="opener"
        class="btn"
        :disabled="!project || !model || model.locked || model.loading || !rows || !!blocked"
        @click="start"
        >Edit PHP settings</UButton
      >
    </div>
    <p v-if="model?.loading" role="status">Reading PHP settings…</p>
    <template v-else-if="!project || !rows">
      <p v-if="!project" class="taskHint">Set by the image</p>
      <p v-else-if="!model" class="taskHint">Not connected yet</p>
      <p v-else-if="model.note" class="taskHint">{{ model.note }}</p>
      <dl>
        <div v-for="(label, key) in phpLabels" :key="key">
          <dt>{{ label }}</dt>
          <dd>
            <input
              class="taskInput"
              :aria-label="label"
              disabled
              :value="extra?.find(([k]) => k === label)?.[1] || '—'"
            />
          </dd>
        </div>
      </dl>
    </template>
    <form v-else ref="form" @submit.prevent="save" novalidate>
      <fieldset :disabled="!!model.locked">
        <dl>
          <template v-for="(label, k) in phpLabels" :key="k">
            <div v-if="rows[k].kind !== 'list'">
              <dt>
                {{ label }}<small v-if="k === 'opcache'">Keeps compiled PHP files in memory.</small
                ><small v-if="!rows[k].editable">{{ rows[k].reason }}</small>
              </dt>
              <dd>
                <template v-if="draft && rows[k].editable">
                  <div class="taskRow">
                    <input
                      v-if="rows[k].kind === 'switch'"
                      :aria-label="label"
                      role="switch"
                      type="checkbox"
                      v-model="draft[k]"
                      :disabled="model.busy"
                    />
                    <input
                      v-else
                      type="number"
                      class="taskInput"
                      :aria-label="label"
                      v-model="draft[k]"
                      :aria-invalid="!!problem(k)"
                      :aria-describedby="problem(k) ? 'php-error-' + k : undefined"
                      :min="rows[k].min"
                      :max="rows[k].max"
                      :disabled="model.busy"
                    />
                    {{ rows[k].unit }}
                  </div>
                  <small :id="'php-error-' + k" v-if="problem(k)" class="red" role="alert">{{
                    problem(k)
                  }}</small>
                </template>
                <template v-else>{{ phpDisplay(values[k], rows[k].unit) }}</template>
              </dd>
            </div>
            <dd
              v-if="k === 'scriptMemory' && !problem('threads') && !problem(k)"
              :class="memory.over ? 'banner' : 'taskHint'"
              aria-live="polite"
            >
              {{ memory.text }}
            </dd>
            <dd
              v-if="k === 'postLimit' && exceedsRoute(values.postLimit, model.routeLimitBytes)"
              class="banner"
            >
              The route {{ model.routePath }} allows only {{ model.routeLimitBytes / 1000000 }} MB.
              <UButton variant="link" class="link" @click="emit('routing')">Routing</UButton>
            </dd>
          </template>
        </dl>
        <div ref="list" class="taskLine">
          <div class="taskRow">
            <strong>PHP directives</strong>
            <UButton
              v-if="draft"
              class="btn smallbtn"
              variant="link"
              :disabled="
                model.busy || !rows.directives.editable || values.directives.length >= model.allowed.length
              "
              @click="add"
              >Add directive</UButton
            >
          </div>
          <p v-if="!values.directives.length" class="taskHint">No directives added.</p>
          <div v-for="(d, i) in values.directives" :key="i" class="directive">
            <template v-if="draft">
              <select
                class="taskInput"
                :aria-label="'Directive ' + (i + 1)"
                :aria-invalid="!!visibleProblem(d)"
                :aria-describedby="visibleProblem(d) ? 'directive-error-' + i : undefined"
                v-model="d.name"
                @change="choose(d)"
                :disabled="model.busy"
              >
                <option value="">Choose a directive</option>
                <option v-if="d.name && !allowed(d.name)">{{ d.name }}</option>
                <option
                  v-for="opt in model.allowed"
                  :key="opt.name"
                  :disabled="values.directives.some((other) => other !== d && other.name === opt.name)"
                >
                  {{ opt.name }}
                </option>
              </select>
              <div v-if="allowed(d.name)" class="taskRow">
                <select
                  v-if="allowed(d.name).kind === 'choice'"
                  class="taskInput"
                  :aria-label="d.name"
                  :aria-invalid="!!visibleProblem(d)"
                  :aria-describedby="visibleProblem(d) ? 'directive-error-' + i : undefined"
                  :disabled="model.busy"
                  v-model="d.value"
                >
                  <option v-for="opt in allowed(d.name).options" :key="opt">{{ opt }}</option>
                </select>
                <input
                  v-else-if="allowed(d.name).kind === 'switch'"
                  role="switch"
                  type="checkbox"
                  :aria-label="d.name"
                  :aria-invalid="!!visibleProblem(d)"
                  :aria-describedby="visibleProblem(d) ? 'directive-error-' + i : undefined"
                  v-model="d.value"
                  :disabled="model.busy"
                />
                <input
                  v-else
                  :type="allowed(d.name).kind === 'number' ? 'number' : 'text'"
                  v-model="d.value"
                  :aria-label="d.name"
                  :aria-invalid="!!visibleProblem(d)"
                  :aria-describedby="visibleProblem(d) ? 'directive-error-' + i : undefined"
                  class="taskInput"
                  :disabled="model.busy"
                />
                {{ allowed(d.name).unit }}
              </div>
              <UButton
                class="link red"
                variant="link"
                :aria-label="'Remove directive ' + (i + 1)"
                :disabled="model.busy"
                @click="draft.directives.splice(i, 1)"
                >Remove</UButton
              >
              <small :id="'directive-error-' + i" v-if="visibleProblem(d)" role="alert" class="red">{{
                visibleProblem(d)
              }}</small>
            </template>
            <template v-else
              ><strong>{{ d.name }}</strong
              >{{ phpDisplay(d.value, allowed(d.name)?.unit) }}</template
            >
          </div>
        </div>
        <template v-if="draft">
          <div class="taskReview">
            <strong>Review PHP settings</strong>
            <p v-for="[label, change] in !invalid ? changes : []" :key="label">{{ label }} · {{ change }}</p>
            <p>
              This starts a new version of the same files. If it does not start, your site stays as it is.
            </p>
            <p>File commands run again. Migrations and data commands do not run.</p>
          </div>
          <p v-if="blocked" class="banner">{{ blocked }}</p>
          <div class="taskRow taskGap">
            <UButton
              type="submit"
              variant="link"
              class="primary"
              :loading="model.busy"
              :disabled="!!blocked || model.busy || invalid"
              >Save and restart</UButton
            >
            <UButton class="link" variant="link" :disabled="model.busy" @click="cancel">Cancel</UButton>
          </div>
        </template>
        <p v-if="model.done" role="status" class="taskReview">{{ model.done }}</p>
      </fieldset>
    </form>
    <p v-if="model?.error" role="alert" class="red">{{ model.error }}</p>
  </section>
</template>
<style scoped>
.phpSettings {
  margin-top: 18px;
  overflow-wrap: anywhere;
}
.phpSettings .taskRow .taskInput {
  flex: 1;
}
.phpSettings dd {
  margin: 0;
}
.phpSettings dd.banner,
.phpSettings dd.taskHint {
  display: block;
  text-align: left;
  width: 100%;
  padding: 12px;
}
.phpSettings input[type='checkbox'] {
  margin: 0;
  width: 20px;
  height: 20px;
  accent-color: var(--blue);
}
.directive {
  display: grid;
  grid-template-columns: minmax(0, 1.25fr) minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px;
  margin-top: 12px;
}
.directive small {
  grid-column: 1/-1;
}
@media (max-width: 720px) {
  .directive {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
