<script setup>
import { nextTick, ref, watch } from 'vue'
const props = defineProps(['parent', 'rows', 'query', 'location'])
defineEmits(['visit'])
const list = ref()
watch(
  () => props.location,
  () => nextTick(() => list.value?.querySelector('button')?.focus())
)
</script>
<template>
  <div class="pickerFolders" ref="list">
    <UButton type="button" variant="link" color="neutral" v-if="parent" @click="$emit('visit', parent)">
      <Icon name="corner-left-up" /> Parent folder
    </UButton>
    <UButton
      type="button"
      variant="link"
      color="neutral"
      v-for="f in rows"
      :key="f.id"
      @click="$emit('visit', f.id)"
    >
      <Icon name="folder" /> {{ f.name }}
      <small v-if="query">{{ f.path }}</small>
      <Icon name="chevron-right" :size="15" />
    </UButton>
    <div class="empty" v-if="!rows.length">
      {{ query ? 'No matching folders.' : 'No subfolders in this directory.' }}
    </div>
  </div>
</template>
