<script setup lang="ts">
import { computed } from 'vue'
import type { NavigationMenuItem } from '@nuxt/ui'

const props = defineProps<{
  section: 'sites' | 'server'
  sites?: string
  server?: string
  compact?: boolean
  sitesOnly?: boolean
}>()
const emit = defineEmits<{ sites: []; server: [] }>()
const items = computed<NavigationMenuItem[]>(() => [
  {
    label: 'Sites',
    icon: 'i-lucide-layers',
    to: props.sites,
    active: props.section === 'sites',
    onSelect: props.sites ? undefined : () => emit('sites')
  },
  ...(props.sitesOnly ? [] : [{
    label: 'Server',
    icon: 'i-lucide-server',
    to: props.server,
    active: props.section === 'server',
    ui: { link: 'serverLink' },
    onSelect: props.server ? undefined : () => emit('server')
  }])
])
</script>

<template>
  <UNavigationMenu class="main-nav" :items="items" variant="link" aria-label="Main" :ui="{ link: 'nav' }">
    <template #item-trailing="{ item }">
      <UIcon v-if="compact && item.label === 'Server'" name="i-lucide-chevron-down" class="size-3" />
    </template>
  </UNavigationMenu>
</template>

<style>
/* Reka inserts a viewport between the root and the list. Stretch it too. */
header .main-nav {
  border: 0;
  margin: 0;
  overflow: visible;
  align-self: stretch;
  height: 100%;
  display: flex;
  align-items: stretch;
}
header .main-nav > div,
header .main-nav [data-slot='list'],
header .main-nav [data-slot='item'] {
  height: 100%;
}
header .main-nav [data-slot='item'] {
  padding: 0;
}
header .main-nav [data-slot='list'] {
  gap: 8px;
}
header .main-nav .nav {
  display: inline-flex;
  align-items: center;
  height: 100%;
  padding: 2px 9px 0;
  border-radius: 0;
  border-bottom: 2px solid transparent;
  font-size: 14px;
  font-weight: 550;
  color: var(--muted, var(--sub));
  gap: 7px;
}
header .main-nav .nav:hover,
header .main-nav .nav[aria-current='page'] {
  color: var(--blue);
}
header .main-nav .nav[aria-current='page'] {
  border-bottom-color: currentColor;
}
header .main-nav [data-slot='linkLeadingIcon'] {
  width: 17px;
  height: 17px;
  color: inherit;
}
@media (max-width: 740px) {
  header .main-nav .nav {
    font-size: 13px;
    gap: 4px;
    padding-inline: 5px;
  }
  header .main-nav [data-slot='list'] {
    gap: 2px;
  }
}
@media (max-width: 500px) {
  header .main-nav [data-slot='linkLeadingIcon'] {
    display: none;
  }
}
</style>
