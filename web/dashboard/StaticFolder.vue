<script setup>
import { computed, watch } from 'vue'
import { choosePublicFolder, publicFolder, spaHint } from './staticSite.js'
const props = defineProps({ form: Object, result: Object })
const folders = computed(() => props.result?.publicFolders || [])
watch(
  folders,
  (rows) => {
    if (!rows.length) return
    const previous = props.form.customRoot && publicFolder(props.form, props.result)
    choosePublicFolder(props.form, previous || (rows.length === 1 ? rows[0] : null))
  },
  { immediate: true }
)
function select(path) {
  props.form.customRoot = true
  choosePublicFolder(
    props.form,
    folders.value.find((r) => r.path === path)
  )
}
</script>
<template>
  <div class="taskGap">
    <label v-if="form.source !== 'working'" class="taskField"
      >Public folder
      <select
        aria-label="Public folder"
        class="taskInput"
        :disabled="!folders.length"
        :value="form.root"
        @change="select($event.target.value)"
        required
      >
        <option value="" disabled>
          {{ folders.length ? 'Choose a public folder' : 'Check files first' }}
        </option>
        <option v-for="folder in folders" :key="folder.path" :value="folder.path">{{ folder.path }}</option>
      </select>
      <small>Only the files in this folder will be published.</small>
    </label>
    <UCheckbox
      v-model="form.spa"
      @update:model-value="form.customSpa = true"
      label="Serve index.html for unknown paths"
      :description="spaHint(form, result) || undefined"
    />
  </div>
</template>
