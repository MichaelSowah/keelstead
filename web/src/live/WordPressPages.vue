<script setup>
// The two pages that belong to the WordPress of a site: finding a plugin or a
// theme, and the review of a new version.
import { computed, watch } from 'vue'
import { useDashboard } from '../../dashboard/context.js'
import WordPressPackages from '../../dashboard/WordPressPackages.vue'
import WordPressUpdate from '../../dashboard/WordPressUpdate.vue'
import '../../dashboard/styles/flow.css'

const { curr, s, go } = useDashboard()
const m = computed(() => curr.value?.ops?.wordpress)
const info = computed(() => curr.value?.wp)
const open = computed(() => m.value && info.value && !info.value.project)
// A reloaded page knows the group from its address. Only a site with a
// WordPress of its own has these pages.
watch(() => [s.wordpressPage, curr.value?.detailLoaded, open.value], () => {
  if (!curr.value?.detailLoaded) return
  if (!open.value) return go('Settings', curr.value)
  if (s.wordpressPage !== 'update') m.value.group = s.wordpressPage
}, { immediate: true })
</script>
<template>
  <div class="guide">
    <p v-if="!open || m.loading" role="status">Loading…</p>
    <WordPressPackages v-else-if="s.wordpressPage !== 'update'" :key="s.wordpressPage" :model="m" :group="s.wordpressPage" :version="info.version" :php="curr.version" :staging="curr.staging"
      @back="m.back()" @search="m.search($event)" @choose="m.choose($event)" @upload="m.upload($event)" />
    <WordPressUpdate v-else :model="m" :site="curr"
      @back="m.back()" @apply="m.action('apply')" @stage="m.stage()" @remove="m.remove($event)" @activate="(...args) => m.activate(...args)" />
  </div>
</template>
