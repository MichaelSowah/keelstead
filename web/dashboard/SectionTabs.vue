<script setup>
import { ref, computed, onMounted, onBeforeUnmount, watch, nextTick } from 'vue'
// icons: the tabs that show an icon in place of their name, at the end of the
// row. notes: why a tab has a dot.
const props = defineProps({ label: String, items: Array, current: String, icons: { type: Object, default: () => ({}) }, notes: { type: Object, default: () => ({}) } })
defineEmits(['change'])
const strip = ref()
const overflow = ref(false)
const choices = computed(() => props.items.map((label) => ({
  label,
  value: label,
  ...(label==='Snapshots'&&{disabled:true,title:'Not connected yet',label:'Snapshots · Not connected yet'}),
  ...(props.icons[label] && { icon: 'i-lucide-' + props.icons[label], ui: { trigger: 'iconTab' } })
})))
// The tab is called by its name. The note is read after it.
const describe = (el, name) => {
  const note = props.notes[name], tab = el?.closest('[role=tab]')
  if (note) tab?.setAttribute('aria-description', note)
  else tab?.removeAttribute('aria-description')
}
function measure() {
  const list = strip.value.querySelector('[role=tablist]')
  overflow.value = list.scrollWidth > strip.value.clientWidth + 1
  const active = list.querySelector('[data-state=active]')
  if (!active) list.scrollLeft = 0
  if (!active || active.classList.contains('iconTab')) return
  // The icons stay in place over the end of the row.
  const icons = [...list.querySelectorAll('.iconTab')].reduce((sum, tab) => sum + tab.offsetWidth, 0)
  list.scrollLeft = active.offsetLeft - (list.clientWidth - icons - active.offsetWidth) / 2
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
  <div ref="strip" class="tabStrip" :class="{ overflows: overflow }">
    <UTabs
      class="section-tabs"
      :aria-label="label + ' sections'"
      variant="link"
      :content="false"
      :items="choices"
      :model-value="current"
      @update:model-value="$emit('change', $event)"
    >
      <template v-if="Object.keys(icons).length" #leading="{ item }">
        <UTooltip v-if="item.icon" :text="notes[item.label] ? item.label + ' · ' + notes[item.label] : item.label" :delay-duration="150" :ui="{ content: 'railTooltip' }">
          <span :ref="(el) => describe(el, item.label)" class="tabIcon">
            <UIcon :name="item.icon" />
            <i v-if="notes[item.label]" class="tabDot"></i>
          </span>
        </UTooltip>
      </template>
    </UTabs>
    <UDropdownMenu
      v-if="overflow"
      :items="
        items.map((name) => ({
          label: name==='Snapshots'?'Snapshots · Not connected yet':name,
          disabled:name==='Snapshots',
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
