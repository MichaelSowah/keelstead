<script setup>
import { importProblem, importTypes } from './database.js'
// Disabled until the server can take a file.
defineProps({ engine: String, optional: Boolean, disabled: Boolean })
const file = defineModel()
function selectFile(event) {
  file.value = event.target.files[0]
  event.target.value = ''
}
</script>
<template>
  <div class="upload">
    <label class="picker" :class="{ off: disabled }">
      <Icon name="upload" :size="17" />
      <span>
        <strong>{{ file ? file.name : optional ? 'Import a file (optional)' : 'Choose a file' }}</strong>
        <small v-if="file">{{ file.size.toLocaleString() }} bytes · Choose a different file</small>
        <small v-else-if="disabled">Not connected yet</small>
        <small v-else>{{ importTypes(engine).split(',').join(', ') }} · Up to 512 MiB</small>
      </span>
      <input
        type="file"
        aria-label="Choose database file"
        :disabled="disabled"
        :accept="importTypes(engine)"
        @change="selectFile"
      />
    </label>
    <UButton v-if="file" variant="link" type="button" class="link" @click="file = null">Remove file</UButton>
    <small v-if="file && importProblem(file, engine)" role="alert" class="red">{{
      importProblem(file, engine)
    }}</small>
  </div>
</template>
<style scoped>
.picker {
  position: relative;
  display: flex;
  gap: 12px;
  align-items: center;
  padding: 16px;
  border: 1px dashed var(--border);
  border-radius: 10px;
  background: var(--hover);
  color: var(--blue);
  overflow-wrap: anywhere;
}
.picker:focus-within,
.picker:not(.off):hover {
  outline: 2px solid var(--blue);
}
.picker.off {
  color: var(--sub);
}
.picker.off input {
  cursor: default;
}
.picker span {
  min-width: 0;
}
.picker input {
  position: absolute;
  inset: 0;
  opacity: 0;
  cursor: pointer;
  width: 100%;
  height: 100%;
  margin: 0;
}
.picker small {
  display: block;
  margin-top: 4px;
  color: var(--sub);
  font-weight: 400;
}
.upload button {
  margin-top: 6px;
}
</style>
