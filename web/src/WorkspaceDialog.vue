<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, shallowRef } from 'vue'
import type { CommandPaletteGroup, InputProps } from '@nuxt/ui'
import { useRouter } from 'vue-router'
import type { Environment, Page } from './api'
import { listSites } from './console'
import { typeName } from './presentation'
import CursorPager from './CursorPager.vue'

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
const page = shallowRef(props.page)
const history = ref(props.page ? props.cursors : [''])
const loading = ref(false)
const failed = ref(false)
const controller = new AbortController()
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
  return entries
})
const groups = computed<CommandPaletteGroup[]>(() => [{
  id: 'destinations',
  items: matches.value.map(entry => ({ label: entry.name, suffix: entry.detail, onSelect: () => choose(entry.path) }))
}])
// The palette's input takes any input attribute; its type lists only the Nuxt UI props.
const input = { 'aria-label': 'Search destinations' } as unknown as InputProps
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
function go(n: number) {
  const next = page.value?.nextCursor
  if (n <= history.value.length) void load(history.value.slice(0, n))
  else if (next) void load([...history.value, next])
}
function choose(path: string) {
  emit('close')
  void router.push(path)
}
onMounted(() => {
  if (props.kind !== 'Quick guide' && !page.value) void load(history.value)
})
onUnmounted(() => controller.abort())
</script>

<template>
  <UModal :open="true" :title="kind" :transition="false" :ui="{ overlay: 'backup-shade', content: 'workspace-dialog' }"
    @update:open="value => { if (!value) emit('close') }">
    <template #body>
      <div v-if="kind === 'Quick guide'" class="guide">
        <strong>Find a site</strong><p>Press ⌘ K or Ctrl K to search by domain or application. Search and filters apply to one page at a time.</p>
        <strong>Check site health</strong><p>Open a site to check its live revision, worker counts and scheduler.</p>
        <strong>Back up a site</strong><p>Choose Back up, review the domain and revision, then confirm. Keep the job link to check progress later.</p>
      </div>
      <template v-else>
        <UCommandPalette v-model:search-term="query" class="palette" :groups="groups" :loading="loading" :input="input"
          placeholder="Search this page…" :fuse="{ resultLimit: 40 }" :ui="{ input: 'find' }">
          <template #empty><p role="status">{{ loading ? 'Loading sites…' : 'No matches on this page.' }}</p></template>
        </UCommandPalette>
        <UAlert v-if="!loading && (failed || cooldown)" class="alert" color="error" variant="subtle" role="alert" title="Unable to load sites.">
          <template #actions><UButton variant="outline" color="neutral" :disabled="!!cooldown" @click="load(history)">Try again</UButton></template>
        </UAlert>
        <CursorPager v-if="page && (page.nextCursor || history.length > 1)" :number="history.length" :more="!!page.nextCursor"
          :disabled="loading || !!cooldown" @go="go" />
      </template>
    </template>
  </UModal>
</template>
