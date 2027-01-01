<script setup>
// Keep one result per site. When its controls aren't on this page, it's
// still available in the site header.
import { computed, ref, watch } from 'vue'
import { useDashboard } from './context.js'
const props = defineProps({ place: { type: String, default: 'header' } })
const { curr, s, siteProgress, note } = useDashboard()
const key = computed(() => s.live ? curr.value.id : (curr.value?.id || 0) + '/' + s.page)
const results = computed(() => (s.live ? s.update : s.flow).results)
const result = computed(() => {
  const item = results.value[key.value]
  if (!item) return
  const power = ['start', 'stop', 'restart'].includes(item.operation)
  const inline = power && curr.value && (s.page === 'Settings' || s.live && s.page === 'Deployments' && curr.value.detailLoaded)
  if (props.place === (inline ? s.page : 'header')) return item
})
const working = computed(() => result.value?.kind === 'working')
const bar = ref(null)
// A button at the bottom of the viewport can push the response below it.
// Reveal it on submission without moving focus or chasing later updates.
watch(result, (item, previous) => {
  if (!item || !bar.value) return
  const rect = bar.value.getBoundingClientRect()
  if (props.place === 'header') {
    if (!s.live && rect.bottom < 60) note(item.text)
  } else if (rect.bottom > innerHeight && (!previous || rect.top < innerHeight)) {
    bar.value.scrollIntoView({ block: 'nearest' })
  }
}, { flush: 'post' })
</script>
<template>
  <div v-if="result" class="reviewResults" ref="bar">
    <div class="reviewResult" role="status">
      <Icon :name="{ working: 'loader', done: 'circle-check', info: 'info' }[result.kind] || 'triangle-alert'" :class="{ spin: working }" :size="17" />
      <span>{{ result.text }}</span>
      <UButton v-if="result.retry" variant="link" class="link" :disabled="s.rights?.readOnly" :title="s.rights?.readOnly?'Your role cannot do this.':undefined" @click="result.retry()">Retry same request</UButton>
      <UButton v-else-if="result.job && (result.update || result.kind === 'review')" variant="link" class="link" @click="siteProgress(curr, result)">
        {{ working ? 'View progress' : result.kind === 'review' ? 'View job' : 'View details' }}
      </UButton>
      <UButton v-if="!working" variant="link" class="ic" aria-label="Dismiss result" @click="delete results[key]"><Icon name="x" :size="15" /></UButton>
    </div>
  </div>
</template>
