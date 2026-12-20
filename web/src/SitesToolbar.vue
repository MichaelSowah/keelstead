<script setup lang="ts">
type Choice = { label: string; value: string }
defineProps<{ typeItems: Choice[]; sortItems: Choice[]; extended?: boolean }>()
const search = defineModel<string>('search', { required: true })
const typeChoice = defineModel<string>('type', { required: true })
const sortChoice = defineModel<string>('sort', { required: true })
const layout = defineModel<'Grid' | 'List'>('layout', { required: true })
const layouts = [
  { value: 'List', icon: 'i-lucide-list' },
  { value: 'Grid', icon: 'i-lucide-layout-grid' }
] as const
</script>

<template>
  <div :class="extended ? 'siteTools' : 'tools'">
    <UInput
      v-model="search"
      :class="extended ? 'siteSearch' : 'find'"
      type="search"
      icon="i-lucide-search"
      variant="none"
      :placeholder="extended ? 'Search sites…' : 'Search this page…'"
      :aria-label="extended ? 'Search sites' : 'Search sites on this page'"
    />
    <slot />
    <USelect
      v-model="typeChoice"
      :items="typeItems"
      aria-label="Site type"
      :class="extended ? 'refSelect' : 'ks-select'"
      variant="none"
      icon="i-lucide-list-filter"
      trailing-icon="i-lucide-chevron-down"
      selected-icon="i-lucide-check"
      :content="{ align: 'start', sideOffset: 4 }"
      :ui="{ content: extended ? 'ksChoices' : 'ks-choices' }"
    />
    <USelect
      v-model="sortChoice"
      :items="sortItems"
      aria-label="Sort sites"
      :class="extended ? 'refSelect sortSites' : 'ks-select'"
      variant="none"
      icon="i-lucide-arrow-down-up"
      trailing-icon="i-lucide-chevron-down"
      selected-icon="i-lucide-check"
      :content="{ align: 'start', sideOffset: 4 }"
      :ui="{ content: extended ? 'ksChoices' : 'ks-choices' }"
    />
    <UFieldGroup :class="extended ? 'toggleView' : 'segmented'" role="group" aria-label="Site layout">
      <UButton
        v-for="view in layouts"
        :key="view.value"
        :icon="view.icon"
        color="neutral"
        variant="ghost"
        square
        :aria-label="view.value + ' view'"
        :title="view.value + ' view'"
        :aria-pressed="view.value === layout"
        @click="layout = view.value"
      />
    </UFieldGroup>
  </div>
</template>
