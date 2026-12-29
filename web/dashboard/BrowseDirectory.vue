<script setup>
import { computed, ref, watch } from 'vue'
import PickerFolders from './PickerFolders.vue'
import TaskDialog from './TaskDialog.vue'
const props = defineProps(['folders', 'reason', 'connected', 'root'])
const emit = defineEmits(['select'])
const path = ref(null),
  query = ref('')
const parent = computed(() =>
  path.value === '.' ? null : path.value.split('/').slice(0, -1).join('/') || '.'
)
const rows = computed(() => {
  const prefix = path.value === '.' ? '' : path.value + '/'
  const search = query.value.trim().toLowerCase()
  const seen = new Map()
  for (const folder of props.folders) {
    if (folder === '.' || !folder.startsWith(prefix)) continue
    const parts = folder.slice(prefix.length).split('/')
    let id = prefix
    for (const name of parts) {
      id += name
      if (name.toLowerCase().includes(search)) seen.set(id, { name, id, path: id })
      if (!search) break
      id += '/'
    }
  }
  return [...seen.values()]
})
function visit(folder) {
  query.value = ''
  path.value = folder
}
function choose() {
  emit('select', path.value)
  path.value = null
}
watch(
  () => props.folders,
  () => {
    path.value = null
  }
)
</script>
<template>
  <div>
    <UButton
      type="button"
      variant="link"
      class="btn"
      :disabled="!connected || !!reason || !folders?.length"
      @click="visit(folders.includes(root) ? root : '.')"
      >Browse directory</UButton
    >
    <small v-if="!connected">Not connected yet</small><small v-else-if="reason">{{ reason }}</small>
    <TaskDialog
      v-if="path !== null && folders?.length"
      title="Browse directory"
      submit="Use this directory"
      @submit="choose"
      @close="path = null"
    >
      <div class="explorer">
        <div class="pickerBar">
          <strong>Release</strong><span class="directoryPath" aria-live="polite">{{ path }}</span>
        </div>
        <label class="taskField"
          >Search folders<input class="taskInput" type="search" v-model="query" @keydown.enter.prevent
        /></label>
        <PickerFolders :location="path" :parent="parent" :rows="rows" :query="query.trim()" @visit="visit" />
      </div>
    </TaskDialog>
  </div>
</template>
