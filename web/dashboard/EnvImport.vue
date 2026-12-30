<script setup>
// Paste or choose a .env file, look at its names and pick what to save. The
// text is read here in the browser. Values are never shown.
import { computed, nextTick, ref, watch } from 'vue'
import ListPager from '../src/ListPager.vue'
import { importRequest, importRows, linked, needsAttention, rowNotes } from './envImport.js'

const props = defineProps({
  // See importRows. engine also decides whether there is a database to connect.
  context: { type: Object, default: () => ({}) },
  busy: Boolean,
  retry: Boolean,
  problem: String
})
const emit = defineEmits(['pick', 'cancel', 'change'])
const text = ref('')
const read = ref(null)
const asked = computed(() => props.context.asked)
const connect = ref(true)
const only = ref(false)
const error = ref('')
const page = ref(1)
const size = ref(25)
const area = ref()
const head = ref()
const title = 'Import .env'

const rows = computed(() => read.value?.rows || [])
const links = computed(() => rows.value.filter((r) => r.link && !r.blocked))
const attention = computed(() => rows.value.filter((r) => needsAttention(r, connect.value)))
const shown = computed(() => (only.value ? attention.value : rows.value))
const pages = computed(() => Math.max(1, Math.ceil(shown.value.length / size.value)))
const visible = computed(() => shown.value.slice((page.value - 1) * size.value, page.value * size.value))
const chosen = computed(() => rows.value.filter((r) => r.use && !r.blocked))
const replacesDatabase = computed(() => chosen.value.some((r) => props.context.supplied?.includes(r.name)))
const all = computed(() => shown.value.some((r) => !r.blocked) && shown.value.every((r) => r.use || r.blocked))
watch([only, connect, size], () => { page.value = 1 })
watch(() => attention.value.length, (n) => { if (!n) only.value = false })
watch(pages, (n) => { if (page.value > n) page.value = n })
watch([rows, connect], () => emit('change'), { deep: true })
const linkNames = computed(() => {
  const names = links.value.map((r) => r.name)
  return names.length > 3 ? names.slice(0, 2).join(', ') + ' and ' + (names.length - 2) + ' more' : names.join(', ')
})

function review() {
  const result = importRows(text.value, props.context)
  if (!result.rows.length) {
    error.value = asked.value ? 'None of the names that are asked for is in this text.' : result.left[0] || 'There are no variables in this text.'
    return
  }
  error.value = ''
  text.value = ''
  connect.value = true
  only.value = false
  page.value = 1
  read.value = result
  nextTick(() => head.value?.focus())
}
async function choose(event) {
  const file = event.target.files[0]
  event.target.value = ''
  if (!file) return
  if (file.size > 256 * 1024) {
    error.value = 'This file is too large for a .env file.'
    return
  }
  try {
    text.value = new TextDecoder('utf-8', { fatal: true }).decode(await file.arrayBuffer())
  } catch {
    error.value = 'This file is not text.'
    return
  }
  review()
}
function back() {
  read.value = null
  error.value = ''
  emit('change')
  nextTick(() => area.value?.focus())
}
function toggleAll(on) {
  for (const r of shown.value) if (!r.blocked) r.use = on
}
const pick = () => emit('pick', { rows: chosen.value, connect: connect.value })
defineExpose({ variables: () => importRequest(rows.value, connect.value) })
</script>
<template>
  <div class="envImport" role="group" :aria-label="title">
    <div class="between">
      <h3 ref="head" tabindex="-1">{{ title }}</h3>
      <UButton variant="link" class="ic" aria-label="Close import" :disabled="busy" @click="emit('cancel')"><Icon name="x" /></UButton>
    </div>
    <template v-if="!read">
      <label class="taskField"
        >Paste the contents of your .env file
        <textarea
          ref="area"
          v-model="text"
          class="taskInput envText"
          rows="9"
          spellcheck="false"
          autocomplete="off"
          autocapitalize="off"
          placeholder="APP_NAME=&quot;My app&quot;"
          @input="error = ''"
        ></textarea>
      </label>
      <p class="taskHint">Nothing is saved until you have looked at the list.</p>
      <p v-if="error" role="alert" class="red">{{ error }}</p>
      <div class="taskRow taskGap">
        <UButton variant="link" class="primary" :disabled="!text.trim()" @click="review">Continue</UButton>
        <label class="btn envFile"
          ><input type="file" aria-label="Choose a .env file" @change="choose" />Choose file</label
        >
        <small class="taskHint">On a Mac, press Command + Shift + . to see hidden files.</small>
      </div>
    </template>
    <template v-else>
      <p role="status">{{ chosen.length }} of {{ rows.length }} variables chosen</p>
      <fieldset class="envReview" :disabled="busy || retry">
        <div v-if="read.left.length" class="banner envLeft" role="status">
          <strong>Left out</strong>
          <ul><li v-for="line in read.left" :key="line">{{ line }}</li></ul>
        </div>
        <UCheckbox
          v-if="links.length"
          v-model="connect"
          class="taskGap"
          label="Connect to this site’s database"
          :description="'Fills ' + linkNames + ' from the database Keelstead created.'"
        />
        <UCheckbox v-if="attention.length" v-model="only" class="taskGap" :label="'Show only the ' + attention.length + ' to check'" />
        <div class="taskTable">
          <table aria-label="Variables to import">
            <thead>
              <tr>
                <th class="envTick"><input type="checkbox" aria-label="Choose all" :checked="all" @change="toggleAll($event.target.checked)" /></th>
                <th class="envName">Name</th>
                <th>Value</th>
                <th v-if="!asked">Type</th>
                <th>Note</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="r in visible" :key="r.name" :class="{ envOff: !r.use }">
                <td class="envTick"><input v-model="r.use" type="checkbox" :aria-label="'Import ' + r.name" :disabled="!!r.blocked" /></td>
                <td data-label="Name"><strong>{{ r.name }}</strong></td>
                <td class="envValue" data-label="Value">{{ linked(r, connect) ? 'From the database' : r.value ? '••••••••' : 'Empty value' }}</td>
                <td v-if="!asked" data-label="Type">
                  <span v-if="r.locked || r.blocked || linked(r, connect)">Secret</span>
                  <USelect v-else v-model="r.type" :items="['Secret', 'Setting']" class="ksSelect envType" :aria-label="'Type of ' + r.name" :disabled="busy || retry" :ui="{ content: 'ksChoices' }">
                    <template #trailing><Icon name="chevron-down" :size="15" /></template>
                  </USelect>
                </td>
                <td data-label="Note"><small v-for="note in rowNotes(r, connect)" :key="note" :class="{ red: r.blocked }">{{ note }}</small></td>
              </tr>
            </tbody>
          </table>
        </div>
        <ListPager v-if="shown.length > 25" kind="Variable" :number="page" :size="size" :total="shown.length" @go="page = $event" @resize="size = $event" />
        <p v-if="!asked" class="taskHint taskGap">A secret is never shown again. A setting stays readable.</p>
        <p v-if="replacesDatabase" class="taskHint">Your database settings replace the automatic connection variables.</p>
      </fieldset>
      <slot name="password" />
      <p v-if="problem" role="alert" class="red">{{ problem }}</p>
      <div class="taskRow taskGap envEnd">
        <UButton variant="link" class="btn" :disabled="busy || retry" @click="back">Back</UButton>
        <slot name="actions" :count="chosen.length">
          <UButton variant="link" class="primary" :disabled="!chosen.length" @click="pick">Add {{ chosen.length }} variable{{ chosen.length === 1 ? '' : 's' }}</UButton>
        </slot>
      </div>
    </template>
  </div>
</template>
<style scoped>
.envImport { padding: 18px 20px; border: 1px solid var(--border); border-radius: 10px; margin: 14px 0; min-width: 0; }
.envImport h3 { font-size: 15px; outline: none; }
.envText { font: 12.5px/1.6 ui-monospace, monospace; }
.envReview { border: 0; padding: 0; margin: 0; min-width: 0; }
.envFile { position: relative; overflow: hidden; cursor: pointer; }
.envFile input { position: absolute; inset: 0; opacity: 0; cursor: pointer; }
.envFile:focus-within { outline: 2px solid var(--blue); outline-offset: 1px; }
.envLeft ul { margin: 6px 0 0; padding-left: 18px; list-style: disc; }
.envLeft { display: block; }
.envImport td .envType { width: 104px; height: 34px; margin: 0; }
.envImport .envLeft { margin: 12px 0 0; }
.envImport :is(td, th):last-child { text-align: left; max-width: none; }
.envTick { width: 34px; }
.envName { width: 32%; }
.envValue { white-space: nowrap; }
.envTick input { width: 16px; height: 16px; display: block; accent-color: var(--blue); }
.envOff strong, .envOff td { color: var(--sub); }
.envImport td strong { overflow-wrap: anywhere; }
.envImport td small { display: block; }
.envEnd { justify-content: flex-end; }
@media (max-width: 760px) {
  .envImport td[data-label='Note'] { text-align: right; }
  .envImport td .envType { justify-self: end; }
}
</style>
