<script setup>
// The open file of the page Files, in the place of the list.
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import CodeEditor from './CodeEditor.vue'
import { languageOf } from './codeEditor.js'
import { useDashboard } from './context.js'

const { fm, openFile: file, unsaved, leaveFile, saveFile } = useDashboard()
const page = ref(null), editor = ref(null)
const at = ref({ line: 1, column: 1 })
const wrap = ref(innerWidth < 700) // A phone shows too little of a long line.
const changed = computed(() => unsaved())
const state = computed(() =>
  file.value.sending ? 'Saving file…' : !file.value.editing ? 'Read only' : changed.value ? 'Not saved' : file.value.saved ? 'Saved' : '')
const before = computed(() => file.value.editing && file.value.file.versions[0])
function discard() {
  const then = file.value.exit
  file.value = null
  then()
}
// The question comes into view.
watch(() => !!file.value?.exit, async (asks) => {
  if (!asks) return
  await nextTick()
  page.value?.querySelector('.banner')?.scrollIntoView({ block: 'nearest' })
})
function restore(text) {
  file.value.values.content = file.value.fit?.(text) ?? text
}
function stay() {
  file.value.exit = null
  editor.value.focus()
}
onMounted(() => {
  // The file gets the whole window below the header.
  page.value.closest('.explorer')?.scrollIntoView({ block: 'start' })
})
defineExpose({ find: () => editor.value?.find() })
</script>
<template>
  <div ref="page" class="fileText">
    <div v-if="file.exit" class="banner" role="alert">
      Discard unsaved edits?
      <UButton variant="link" color="neutral" class="link" @click="stay">Keep editing</UButton>
      <UButton variant="link" color="neutral" class="red" :disabled="file.sending" @click="discard">Discard</UButton>
    </div>
    <div v-if="file.error" class="banner" role="alert">
      {{ file.error }}
      <UButton v-if="file.conflict" variant="link" class="link" @click="file.reload(file)">Load the new one</UButton>
      <UButton v-if="file.conflict || file.gone" variant="link" class="btn" @click="saveFile(file, true)">Save as a new file</UButton>
    </div>
    <CodeEditor
      ref="editor"
      v-model="file.values.content"
      label="File content"
      :name="file.file.name"
      :readonly="!file.editing || !!(file.sending && file.copying)"
      :wrap="wrap"
      @save="saveFile(file)"
      @place="at = $event"
    />
    <div class="fileFacts">
      <UButton variant="link" color="neutral" title="Go to line" @click="editor.goTo()">
        Line {{ at.line }}, column {{ at.column }}
      </UButton>
      <span>{{ languageOf(file.file.name)?.label || 'Text' }}</span>
      <UCheckbox v-model="wrap" label="Wrap lines" />
      <UButton v-if="!file.sending && file.draft != null" variant="link" class="link" @click="restore(file.draft)">
        Restore my edits
      </UButton>
      <UButton v-if="before !== undefined && before !== false && !file.sending" variant="link" color="neutral" class="link"
        @click="restore(before)">Load previous version</UButton>
      <span class="fileState" role="status">{{ state }}</span>
    </div>
  </div>
</template>
