<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { RouterLink } from 'vue-router'
import type { Page, Summary } from './api'
import { typeIcon, typeName } from './presentation'
import { environment } from './useBackup'
import { layout } from './display'

const props = defineProps<{ page: Page; number: number; disabled: boolean }>()
const emit = defineEmits<{ previous: []; next: []; backup: [item: Summary]; failure: [error: unknown] }>()
const search = ref('')
const type = ref('')
const sort = ref('')
const types = computed(() => [...new Set(props.page.items.map(item => item.type))].sort())
// Nuxt UI selects need non-empty values: 'all' and 'default' stand for no choice.
const typeItems = computed(() => [{ label: 'All types', value: 'all' }, ...types.value.map(key => ({ label: typeName(key), value: key }))])
const typeChoice = computed({ get: () => type.value || 'all', set: (v: string) => { type.value = v === 'all' ? '' : v } })
const sortItems = [{ label: 'Sort by', value: 'default' }, { label: 'Domain', value: 'domain' }]
const sortChoice = computed({ get: () => sort.value || 'default', set: (v: string) => { sort.value = v === 'default' ? '' : v } })
const filtered = computed(() => {
  const term = search.value.trim().toLowerCase()
  const items = props.page.items.filter(item => (!type.value || item.type === type.value)
    && (item.domain + ' ' + typeName(item.type)).toLowerCase().includes(term))
  if (sort.value === 'domain') items.sort((a, b) => a.domain.localeCompare(b.domain))
  return items
})
function clearFilters() {
  search.value = type.value = ''
}
const selected = shallowRef<Summary>()
const liveURL = ref('')
const message = ref('')
const manualCopy = ref('')
watch(() => props.page, () => {
  selected.value = undefined
  clearFilters()
})
watch([filtered, layout], () => { selected.value = undefined })
watch(selected, async (item, _, cleanup) => {
  liveURL.value = message.value = manualCopy.value = ''
  if (!item || props.disabled) return
  // List rows have no lifecycle information. Check only the chosen site.
  const controller = new AbortController()
  cleanup(() => controller.abort())
  try {
    const details = await environment(item.id, controller.signal)
    if (details.state === 'public-active' && details.domain === item.domain && /^[a-z0-9.-]+$/i.test(item.domain)) {
      liveURL.value = 'https://' + item.domain
    }
  } catch (error) {
    if (!controller.signal.aborted) emit('failure', error)
  }
})
async function copy(item: Summary) {
  try {
    await navigator.clipboard.writeText(item.domain)
    if (selected.value === item) message.value = 'Domain copied'
  } catch {
    if (selected.value === item) manualCopy.value = item.domain
  }
}
</script>

<template>
  <div class="title"><h1>Sites</h1><span class="count">{{ page.items.length }} on this page</span></div>
  <div v-if="page.items.length" class="tools">
    <label class="find"><UIcon name="i-lucide-search" />
      <input type="search" v-model="search" placeholder="Search this page…" aria-label="Search sites on this page">
    </label>
    <USelect v-model="typeChoice" :items="typeItems" aria-label="Site type" class="ks-select" variant="none"
      icon="i-lucide-list-filter" trailing-icon="i-lucide-chevron-down" selected-icon="i-lucide-check"
      :content="{ align: 'start', sideOffset: 4 }" :ui="{ content: 'ks-choices' }" />
    <USelect v-model="sortChoice" :items="sortItems" aria-label="Sort sites" class="ks-select" variant="none"
      icon="i-lucide-arrow-down-up" trailing-icon="i-lucide-chevron-down" selected-icon="i-lucide-check"
      :content="{ align: 'start', sideOffset: 4 }" :ui="{ content: 'ks-choices' }" />
    <div class="segmented" role="group" aria-label="Site layout">
      <button v-for="view in (['List','Grid'] as const)" :key="view" :aria-label="view + ' view'"
        :title="view + ' view'" :aria-pressed="view === layout" @click="layout = view">
        <UIcon :name="view === 'Grid' ? 'i-lucide-layout-grid' : 'i-lucide-list'" />
      </button>
    </div>
  </div>
  <div v-if="filtered.length" :class="{ card: layout === 'List' }">
    <table class="sites" :class="{ cards: layout === 'Grid' }" aria-label="Sites">
      <thead><tr><th>Domain</th><th>Application</th><th>Live revision</th><th aria-label="Quick actions"></th></tr></thead>
      <tbody><tr v-for="item in filtered" :key="item.id">
        <td><RouterLink class="domain" :to="'/environments/' + item.id">
          <span class="symbol" :data-type="item.type"><UIcon :name="typeIcon(item.type)" /></span>{{ item.domain }}
        </RouterLink></td>
        <td><small v-if="layout === 'Grid'" aria-hidden="true">Application</small>{{ typeName(item.type) }}</td>
        <td><small v-if="layout === 'Grid'" aria-hidden="true">Live revision</small>
          <span class="revision"><UIcon name="i-lucide-git-commit-horizontal" />r{{ item.revision }}</span>
        </td>
        <td>
          <UPopover :open="selected === item" @update:open="value => { if (value || selected === item) selected = value ? item : undefined }"
            :content="{ align: 'end', sideOffset: 4 }">
            <button class="more" :aria-label="'Quick actions for ' + item.domain"><UIcon name="i-lucide-ellipsis" /></button>
            <template #content>
              <div class="actions">
                <a v-if="liveURL" :href="liveURL" target="_blank" rel="noopener noreferrer"><UIcon name="i-lucide-external-link" />Open site</a>
                <button v-else disabled><UIcon name="i-lucide-external-link" />Open site</button>
                <button @click="copy(item)"><UIcon name="i-lucide-copy" />{{ message || 'Copy domain' }}</button>
                <input v-if="manualCopy" aria-label="Copy domain manually" :value="manualCopy" readonly @focus="($event.target as HTMLInputElement).select()">
                <button :disabled="disabled" @click="emit('backup', item)"><UIcon name="i-lucide-cloud-upload" />Create backup</button>
              </div>
            </template>
          </UPopover>
        </td>
      </tr></tbody>
    </table>
  </div>
  <p v-else class="card empty">{{ page.items.length ? 'No matching sites on this page.' : 'No sites on this page.' }}</p>
  <div class="results" v-if="search || type" role="status">
    {{ filtered.length }} of {{ page.items.length }} on this page
    <button @click="clearFilters">Clear filters</button>
  </div>
  <div class="pages" v-if="page.nextCursor || number > 1">
    <UButton variant="outline" :disabled="disabled || number < 2" @click="emit('previous')">Previous</UButton>
    <span>Page {{ number }}</span>
    <UButton variant="outline" :disabled="disabled || !page.nextCursor" @click="emit('next')">Next</UButton>
  </div>
</template>
