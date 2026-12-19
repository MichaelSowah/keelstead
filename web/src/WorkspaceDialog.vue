<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import type { Environment, Page } from './api'
import { listSites } from './console'
import { typeName } from './presentation'

const props = defineProps<{
  kind: 'Search Keelstead' | 'Switch site' | 'Quick guide'
  page?: Page
  site?: Environment
  cursors: string[]
  cooldown: number
}>()
const emit = defineEmits<{ close: []; failure: [error: unknown] }>()
const router = useRouter()
const query = ref('')
const index = ref(0)
const page = shallowRef(props.page)
const history = ref(props.page ? props.cursors : [''])
const loading = ref(false)
const failed = ref(false)
const controller = new AbortController()
const search = ref<HTMLInputElement>()
const matches = computed(() => {
  const entries = (page.value?.items ?? []).map(item => ({
    name: item.domain, detail: typeName(item.type), path: '/environments/' + item.id
  }))
  if (props.kind === 'Search Keelstead') {
    entries.unshift({ name: 'Sites', detail: 'All sites', path: '/environments' })
    if (props.site) {
      const path = '/environments/' + props.site.id
      entries.push({ name: 'Overview', detail: props.site.domain, path },
        { name: 'Backups', detail: props.site.domain, path: path + '#backups' })
    }
  }
  return entries.filter(entry => (entry.name + ' ' + entry.detail).toLowerCase().includes(query.value.trim().toLowerCase()))
})
async function load(stack: string[]) {
  if (loading.value || props.cooldown) return
  loading.value = true
  failed.value = false
  try {
    page.value = await listSites(stack.at(-1), controller.signal)
    history.value = stack
  } catch (error) {
    if (!controller.signal.aborted) {
      failed.value = true
      emit('failure', error)
    }
  } finally {
    loading.value = false
  }
}
function move(step: number) {
  const count = matches.value.length
  if (!count) return
  index.value = (index.value + step + count) % count
  document.getElementById('result-' + index.value)?.scrollIntoView({ block: 'nearest' })
}
function choose(i: number) {
  const entry = matches.value[i]
  if (entry) {
    emit('close')
    void router.push(entry.path)
  }
}
watch(matches, () => { index.value = 0 })
onMounted(() => {
  if (props.kind === 'Quick guide') return
  void nextTick(() => search.value?.focus())
  if (!page.value) void load(history.value)
})
onUnmounted(() => controller.abort())
</script>

<template>
  <UModal :open="true" :title="kind" :transition="false" :close="false" :ui="{ overlay: 'backup-shade', content: 'workspace-dialog' }"
    @update:open="value => { if (!value) emit('close') }">
    <template #body>
      <button class="more close" aria-label="Close" @click="emit('close')"><UIcon name="i-lucide-x" /></button>
      <div v-if="kind === 'Quick guide'" class="guide">
        <strong>Find a site</strong><p>Press ⌘ K or Ctrl K to search by domain or application. Search and filters apply to one page at a time.</p>
        <strong>Check site health</strong><p>Open a site to check its live revision, worker counts and scheduler.</p>
        <strong>Back up a site</strong><p>Choose Back up, review the domain and revision, then confirm. Keep the job link to check progress later.</p>
      </div>
      <template v-else>
        <label class="find"><UIcon name="i-lucide-search" />
          <input ref="search" v-model="query" type="search" role="combobox" aria-label="Search destinations" aria-expanded="true"
            aria-controls="destinations" :aria-activedescendant="matches.length ? 'result-' + index : undefined"
            placeholder="Search this page…" @keydown.down.prevent="move(1)" @keydown.up.prevent="move(-1)" @keydown.enter.prevent="choose(index)">
        </label>
        <div id="destinations" class="destinations" role="listbox" aria-label="Destinations">
          <button v-for="(entry, i) in matches" :key="entry.name + entry.path" :id="'result-' + i" role="option"
            tabindex="-1" :aria-selected="i === index" @click="choose(i)">{{ entry.name }}<span>{{ entry.detail }}</span></button>
        </div>
        <p v-if="loading" role="status">Loading sites…</p>
        <p v-else-if="failed || cooldown" role="alert">Unable to load sites. <button :disabled="!!cooldown" @click="load(history)">Try again</button></p>
        <p v-else-if="!matches.length" role="status">No matches on this page.</p>
        <div class="pages" v-if="page && (page.nextCursor || history.length > 1)">
          <UButton variant="outline" :disabled="loading || !!cooldown || history.length < 2" @click="load(history.slice(0,-1))">Previous</UButton>
          <span>Page {{ history.length }}</span>
          <UButton variant="outline" :disabled="loading || !!cooldown || !page.nextCursor" @click="load([...history, page.nextCursor])">Next</UButton>
        </div>
      </template>
    </template>
  </UModal>
</template>
