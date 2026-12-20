<script setup>
import { ref, computed, onMounted, onBeforeUnmount, watch, nextTick } from 'vue'
const props = defineProps({ label: String, items: Array, current: String })
defineEmits(['change'])
const strip = ref()
const overflow = ref(false)
const choices = computed(() => props.items.map((label) => ({ label, value: label })))
function measure() {
  const list = strip.value.querySelector('[role=tablist]')
  overflow.value = list.scrollWidth > strip.value.clientWidth + 1
  const active = list.querySelector('[data-state=active]')
  if (active) list.scrollLeft = active.offsetLeft - (list.clientWidth - active.offsetWidth) / 2
}
const resize = new ResizeObserver(measure)
onMounted(() => {
  resize.observe(strip.value)
  resize.observe(strip.value.firstElementChild)
})
onBeforeUnmount(() => resize.disconnect())
watch(
  () => [props.items, props.current],
  () => nextTick(measure)
)
</script>
<template>
  <div ref="strip" class="tabStrip">
    <UTabs
      class="section-tabs"
      :aria-label="label + ' sections'"
      variant="link"
      :content="false"
      :items="choices"
      :model-value="current"
      @update:model-value="$emit('change', $event)"
    />
    <UDropdownMenu
      v-if="overflow"
      :items="
        items.map((name) => ({
          label: name,
          icon: name === current ? 'i-lucide-check' : undefined,
          onSelect: () => $emit('change', name)
        }))
      "
      :ui="{ content: 'ksMenu' }"
      :content="{ align: 'end' }"
    >
      <UButton
        color="neutral"
        variant="outline"
        square
        icon="i-lucide-chevron-down"
        :aria-label="'All ' + label + ' sections'"
        class="all-sections"
      />
    </UDropdownMenu>
  </div>
</template>
