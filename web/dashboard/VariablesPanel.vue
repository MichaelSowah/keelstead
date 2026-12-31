<script setup>
// The variables of a site, with a search, in pages, and the import of a .env file.
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import ListPager from '../src/ListPager.vue'
import { useDashboard } from './context.js'
import {programFor} from './programs.js'
import EnvImport from './EnvImport.vue'
import OperatorFields from './OperatorFields.vue'
import RecordTable from './RecordTable.vue'
import { submitted } from './access.js'
import { importProblem } from './envImport.js'

const props = defineProps({ records: Object })
defineEmits(['action'])
const { s, curr } = useDashboard()
const flow = computed(() => s.flow)
// Only the server can lose an answer.
const retry = computed(() => !!s.live && !!flow.value.retry)
const search = ref('')
const page = ref(1)
const size = ref(25)
const importing = ref(false)
const busy = ref(false)
const problem = ref('')
const picker = ref()

const found = computed(() => {
  const words = search.value.trim().toLowerCase()
  return words ? props.records.rows.filter((r) => r.cells[0].toLowerCase().includes(words)) : props.records.rows
})
const pages = computed(() => Math.max(1, Math.ceil(found.value.length / size.value)))
const shown = computed(() => ({
  ...props.records,
  rows: found.value.slice((page.value - 1) * size.value, page.value * size.value),
  empty: search.value.trim() ? 'No variable with this name.' : props.records.empty
}))
watch([search, size], () => { page.value = 1 })
watch(pages, (n) => { if (page.value > n) page.value = n })
watch(() => curr.value?.id, () => { search.value = ''; page.value = 1; leave() })
onBeforeUnmount(() => { if (importing.value) leave() })

const idle = computed(() => curr.value.stopped || curr.value.registered)
const blocked = computed(() => !idle.value && flow.value.deploying(curr.value))
const main = computed(() => curr.value.db?.find((d) => d.main && d.status !== 'incomplete'))
const context = computed(() => ({
  saved: curr.value.vars,
  managed: [...(curr.value.project ? programFor(curr.value.type)?.managed || [] : []), ...(curr.value.stored?.managed || []), ...curr.value.vars.filter((v) => v.managed).map((v) => v.name)],
  // One of them set by hand turns the others off.
  supplied: main.value?.variables?.some((name) => curr.value.vars.some((v) => v.name === name)) ? [] : main.value?.variables || [],
  engine: main.value?.engine?.split('-')[0] || '',
  laravel: curr.value.settings['Build preset'] === 'Laravel'
}))
function start() {
  leave()
  importing.value = true
}
const opener = ref()
const back = () => nextTick(() => opener.value?.$el?.focus())
function close() {
  if (busy.value) return
  leave()
  back()
}
function leave() {
  importing.value = false
  problem.value = ''
  flow.value?.closeVariable?.()
}
async function save(restart, form) {
  if (busy.value || !form.reportValidity()) return
  const site = curr.value
  const variables = picker.value.variables()
  // A repeated request was checked before, and may be the one that waits.
  if (!retry.value) {
    problem.value = flow.value.changeWaiting(site) ? 'A variable change is already waiting for this deployment. Try again when it finishes.' : importProblem(variables, site.vars.length)
    if (problem.value) return
  }
  flow.value.password = submitted({ currentTarget: form }).password || ''
  busy.value = true
  const failed = await flow.value.saveVariables(site, variables, restart)
  busy.value = false
  // Signed out, on another page or on another site: this form is gone.
  if (curr.value?.id !== site.id || !importing.value) {
    if (failed && flow.value.changes) flow.value.changes[site.id] = { kind: 'failed', text: 'The import was not confirmed. ' + failed.error }
    return
  }
  if (failed) problem.value = failed.error
  else {
    importing.value = false
    flow.value.result(site, '', 'Environment')
    back()
  }
}
// A lost answer repeats the same request, so the choice stays as it was.
const again = ref(false)
function submit(restart, form) {
  if (!retry.value) again.value = restart
  return save(again.value, form)
}
</script>
<template>
  <div class="variablesPanel">
    <div v-if="!importing" class="variablesTools">
      <p v-if="programFor(curr.type) && curr.project" class="taskHint">{{programFor(curr.type).hint}}</p>
      <UInput v-if="records.rows.length" v-model="search" class="siteSearch" variant="none" type="search" icon="i-lucide-search" aria-label="Search variables" placeholder="Search variables" />
      <UButton ref="opener" variant="link" class="btn" v-bind="records.add.attrs" @click="!records.add.attrs?.disabled && start()">Import .env</UButton>
      <UButton variant="link" class="btn" v-bind="records.add.attrs" @click="!records.add.attrs?.disabled && records.add.fn()"><Icon name="plus" :size="15" /> Add variable</UButton>
    </div>
    <form v-else class="variablesImport" autocomplete="off" @submit.prevent="submit(!idle, $event.currentTarget)">
      <EnvImport ref="picker" :context="context" :busy="busy" :retry="retry" :problem="problem" @cancel="close" @change="problem = ''">
        <template #password>
          <p v-if="blocked" role="status">A deployment is running for {{ curr.name }}. Save for later waits for it to finish.</p>
          <p v-else class="taskHint">{{ curr.registered ? 'Changes take effect with the first deployment.' : curr.stopped ? 'Changes take effect the next time you start this site.' : 'Restart ' + curr.name + ' to apply all saved changes, or save now and restart later.' }}</p>
          <OperatorFields v-if="!retry" :sample="!s.live" />
        </template>
        <template #actions="{ count }">
          <UButton v-if="retry" variant="link" class="primary" type="submit" :disabled="busy">{{ busy ? 'Saving…' : 'Retry same request' }}</UButton>
          <template v-else>
            <UButton v-if="!idle" variant="link" class="btn" :disabled="busy || !count" @click="submit(false, $event.currentTarget.form)">Save for later</UButton>
            <UButton variant="link" class="primary" type="submit" :disabled="busy || blocked || !count">{{ busy ? 'Saving…' : 'Save ' + count + (idle ? '' : ' and restart') }}</UButton>
          </template>
        </template>
      </EnvImport>
    </form>
    <RecordTable v-if="!importing" :records="shown" @action="(action) => $emit('action', action)" />
    <ListPager v-if="!importing && found.length > 25" kind="Variable" :number="page" :size="size" :total="found.length" @go="page = $event" @resize="size = $event" />
  </div>
</template>
<style scoped>
.variablesTools { display: flex; flex-wrap: wrap; gap: 10px; justify-content: flex-end; padding: 4px 20px 16px; }
.variablesTools .siteSearch { flex: 1 1 220px; max-width: 340px; margin-right: auto; }
.variablesImport { padding: 4px 20px 20px; border-top: 1px solid var(--line); }
.variablesImport :deep(.envImport) { border: 0; padding: 0; margin: 12px 0 0; }
</style>
