<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import type { DropdownMenuItem, TableColumn } from '@nuxt/ui'
import type { Page, Summary } from './api'
import CursorPager from './CursorPager.vue'
import { typeIcon, typeName } from './presentation'
import { environment } from './useBackup'
import { layout } from './display'

const props = defineProps<{ page: Page; number: number; disabled: boolean }>()
const emit = defineEmits<{ go: [page: number]; backup: [item: Summary]; failure: [error: unknown] }>()
const search = ref('')
const type = ref('')
const sort = ref('')
const types = computed(() => [...new Set(props.page.items.map(item => item.type))].sort())
// Nuxt UI selects need non-empty values: 'all' and 'default' stand for no choice.
const typeItems = computed(() => [{ label: 'All types', value: 'all' }, ...types.value.map(key => ({ label: typeName(key), value: key }))])
const typeChoice = computed({ get: () => type.value || 'all', set: (v: string) => { type.value = v === 'all' ? '' : v } })
const sortItems = [{ label: 'Sort by', value: 'default' }, { label: 'Domain', value: 'domain' }]
const sortChoice = computed({ get: () => sort.value || 'default', set: (v: string) => { sort.value = v === 'default' ? '' : v } })
const layouts = [{ value: 'List', icon: 'i-lucide-list' }, { value: 'Grid', icon: 'i-lucide-layout-grid' }] as const
const columns: TableColumn<Summary>[] = [
  { accessorKey: 'domain', header: 'Domain' },
  { accessorKey: 'type', header: 'Application' },
  { accessorKey: 'revision', header: 'Live revision' },
  { id: 'actions', header: () => '', meta: { class: { th: 'w-px', td: 'w-px' } } }
]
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
watch(() => props.page, () => {
  selected.value = undefined
  clearFilters()
})
watch([filtered, layout], () => { selected.value = undefined })
watch(selected, async (item, _, cleanup) => {
  liveURL.value = message.value = ''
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
    // The menu cannot hold a text field: show the domain so it can be typed.
    if (selected.value === item) message.value = 'Copy blocked: ' + item.domain
  }
}
function actions(item: Summary): DropdownMenuItem[] {
  return [
    { label: 'Open site', icon: 'i-lucide-external-link', to: liveURL.value || undefined, target: '_blank', disabled: !liveURL.value },
    // Keep the menu open so the result of the copy shows in place.
    { label: message.value || 'Copy domain', icon: 'i-lucide-copy', onSelect: (e: Event) => { e.preventDefault(); void copy(item) } },
    { label: 'Create backup', icon: 'i-lucide-cloud-upload', disabled: props.disabled, onSelect: () => emit('backup', item) }
  ]
}
function opened(item: Summary, value: boolean) {
  if (value || selected.value === item) selected.value = value ? item : undefined
}
</script>

<template>
  <div class="title"><h1>Sites</h1><UBadge class="count" color="neutral" variant="soft">{{ page.items.length }} on this page</UBadge></div>
  <div v-if="page.items.length" class="tools">
    <UInput v-model="search" class="find" type="search" icon="i-lucide-search" variant="none"
      placeholder="Search this page…" aria-label="Search sites on this page" />
    <USelect v-model="typeChoice" :items="typeItems" aria-label="Site type" class="ks-select" variant="none"
      icon="i-lucide-list-filter" trailing-icon="i-lucide-chevron-down" selected-icon="i-lucide-check"
      :content="{ align: 'start', sideOffset: 4 }" :ui="{ content: 'ks-choices' }" />
    <USelect v-model="sortChoice" :items="sortItems" aria-label="Sort sites" class="ks-select" variant="none"
      icon="i-lucide-arrow-down-up" trailing-icon="i-lucide-chevron-down" selected-icon="i-lucide-check"
      :content="{ align: 'start', sideOffset: 4 }" :ui="{ content: 'ks-choices' }" />
    <UFieldGroup class="segmented" role="group" aria-label="Site layout">
      <UButton v-for="view in layouts" :key="view.value" :icon="view.icon" color="neutral" variant="ghost" square
        :aria-label="view.value + ' view'" :title="view.value + ' view'" :aria-pressed="view.value === layout" @click="layout = view.value" />
    </UFieldGroup>
  </div>
  <template v-if="filtered.length">
    <UTable v-if="layout === 'List'" class="card sites" :data="filtered" :columns="columns">
      <template #domain-cell="{ row }">
        <ULink class="domain" :to="'/environments/' + row.original.id">
          <span class="symbol" :data-type="row.original.type"><UIcon :name="typeIcon(row.original.type)" /></span>{{ row.original.domain }}
        </ULink>
      </template>
      <template #type-cell="{ row }">{{ typeName(row.original.type) }}</template>
      <template #revision-cell="{ row }">
        <span class="revision"><UIcon name="i-lucide-git-commit-horizontal" />r{{ row.original.revision }}</span>
      </template>
      <template #actions-cell="{ row }">
        <UDropdownMenu :items="actions(row.original)" :open="selected === row.original" :content="{ align: 'end', sideOffset: 4 }"
          :ui="{ content: 'ks-choices' }" @update:open="(value: boolean) => opened(row.original, value)">
          <UButton class="more" icon="i-lucide-ellipsis" color="neutral" variant="ghost" square :aria-label="'Quick actions for ' + row.original.domain" />
        </UDropdownMenu>
      </template>
    </UTable>
    <ul v-else class="site-grid" aria-label="Sites">
      <UCard v-for="item in filtered" :key="item.id" as="li" :ui="{ root: 'site-card', body: 'site-card-body' }">
        <ULink class="domain" :to="'/environments/' + item.id">
          <span class="symbol" :data-type="item.type"><UIcon :name="typeIcon(item.type)" /></span>{{ item.domain }}
        </ULink>
        <div><small>Application</small>{{ typeName(item.type) }}</div>
        <div><small>Live revision</small><span class="revision"><UIcon name="i-lucide-git-commit-horizontal" />r{{ item.revision }}</span></div>
        <UDropdownMenu :items="actions(item)" :open="selected === item" :content="{ align: 'end', sideOffset: 4 }"
          :ui="{ content: 'ks-choices' }" @update:open="(value: boolean) => opened(item, value)">
          <UButton class="more" icon="i-lucide-ellipsis" color="neutral" variant="ghost" square :aria-label="'Quick actions for ' + item.domain" />
        </UDropdownMenu>
      </UCard>
    </ul>
  </template>
  <UCard v-else :ui="{ root: 'card', body: 'empty' }">{{ page.items.length ? 'No matching sites on this page.' : 'No sites on this page.' }}</UCard>
  <div class="results" v-if="search || type" role="status">
    {{ filtered.length }} of {{ page.items.length }} on this page
    <UButton variant="link" @click="clearFilters">Clear filters</UButton>
  </div>
  <CursorPager v-if="page.nextCursor || number > 1" :number="number" :more="!!page.nextCursor" :disabled="disabled" @go="n => emit('go', n)" />
</template>
