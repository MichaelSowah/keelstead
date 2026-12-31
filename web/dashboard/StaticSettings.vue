<script setup>
import { ref, computed, watch } from 'vue'
import { vFocusFirst } from './focusFirst.js'
const props = defineProps({ model: Object, blocked: Boolean })
const emit = defineEmits(['edit', 'save'])
const draft = ref(null)
const current = computed(() => props.model?.current)
const changed = computed(() =>
  ['indexFile', 'spa', 'notFound'].some((k) => draft.value[k] !== current.value[k])
)
watch(
  () => props.model?.done,
  (done) => {
    if (done) draft.value = null
  }
)
function edit() {
  emit('edit')
  const { indexFile, spa, notFound } = current.value
  draft.value = { indexFile, spa, notFound }
}
function submit() {
  if (!changed.value || props.model.busy || props.blocked) return
  emit('save', { ...draft.value, notFound: draft.value.spa ? '' : draft.value.notFound })
}
</script>
<template>
  <div class="runtimeForm">
    <div class="between">
      <h2>Runtime settings</h2>
      <UButton
        v-if="!draft"
        variant="link"
        class="btn"
        :disabled="!current || blocked || model.loading || !!model.readError"
        @click="edit"
      >
        <Icon name="pencil" :size="16" />Edit
      </UButton>
    </div>
    <template v-if="!model">
      <p>Not connected yet</p>
      <fieldset class="taskGrid" disabled>
        <label
          v-for="name in ['Index file', 'SPA fallback', 'Page for missing addresses']"
          :key="name"
          class="taskField"
        >
          {{ name
          }}<select class="taskInput">
            <option>Not connected yet</option>
          </select>
        </label>
      </fieldset>
    </template>
    <p v-else-if="model.loading" role="status">Reading runtime settings…</p>
    <p v-else-if="model.readError" role="alert" class="red">{{ model.readError }}</p>
    <p v-else-if="!current">Deploy files to choose the start page.</p>
    <form
      v-else-if="draft"
      v-focus-first
      @submit.prevent="submit"
      @keydown.esc="!model.busy && (draft = null)"
    >
      <fieldset :disabled="model.busy || blocked">
        <div class="taskGrid">
          <label class="taskField"
            >Index file
            <select aria-label="Index file" class="taskInput" v-model="draft.indexFile" required>
              <option v-for="file in current.htmlFiles" :key="file">{{ file }}</option>
            </select>
          </label>
          <label class="taskField"
            >SPA fallback
            <select aria-label="SPA fallback" class="taskInput" v-model="draft.spa">
              <option :value="true">On</option>
              <option :value="false">Off</option>
            </select>
            <small>Unknown addresses show the start page.</small>
          </label>
          <label class="taskField"
            >Page for missing addresses
            <select
              aria-label="Page for missing addresses"
              class="taskInput"
              :disabled="draft.spa"
              :value="draft.spa ? '' : draft.notFound"
              @change="draft.notFound = $event.target.value"
            >
              <option value="">None</option>
              <option :disabled="!current.htmlFiles.includes('404.html')">404.html</option>
            </select>
            <small v-if="!current.htmlFiles.includes('404.html')">No 404.html in this version.</small>
          </label>
        </div>
        <p class="taskReview">A new version of the same files.</p>
        <p role="alert" class="red" v-if="model.error">{{ model.error }}</p>
        <div class="taskRow taskGap">
          <UButton class="primary" variant="link" type="submit" :loading="model.busy" :disabled="!changed"
            >Save changes</UButton
          >
          <UButton class="btn" variant="link" @click="draft = null">Cancel</UButton>
        </div>
      </fieldset>
    </form>
    <template v-else>
      <dl>
        <div>
          <dt>Index file</dt>
          <dd>{{ current.indexFile }}</dd>
        </div>
        <div>
          <dt>SPA fallback</dt>
          <dd>{{ current.spa ? 'On' : 'Off' }}</dd>
        </div>
        <div>
          <dt>Page for missing addresses</dt>
          <dd>{{ current.notFound || 'None' }}</dd>
        </div>
      </dl>
      <p role="status" v-if="model.done">{{ model.done }}</p>
    </template>
  </div>
</template>
