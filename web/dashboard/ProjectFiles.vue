<script setup>
import { computed, ref, watch } from 'vue'
import {
  checkedTime,
  utcTime,
  fileIdentity,
  fileSize,
  ownerOf,
  repositoryProblem,
  projectProblem,
  startWarning
} from './project.js'
import { asText } from '../src/files.ts'
import RepositoryFields from './RepositoryFields.vue'
import FileCheck from './FileCheck.vue'
const props = defineProps({ form: Object, model: Object, update: Boolean })
const emit = defineEmits([
  'check',
  'cancelUpload',
  'addToken',
  'addVariables',
  'stop',
  'refresh',
  'upload',
  'reset'
])
const retry = ref()
watch(
  () => props.model.error?.code,
  (code) => {
    if (code === 'prepared_changed') retry.value?.$el.focus()
  },
  { flush: 'post' }
)
const invalid = ref('')
const zip = computed(() => props.form.source === 'files')
// The files that somebody changed on the page Files & SSH. There is nothing to choose.
const edited = computed(() => props.form.source === 'working')
const u = computed(() => props.model.upload)
const problem = computed(() =>
  edited.value ? false : zip.value
    ? !!u.value?.error || !props.form.file || u.value?.state !== 'done'
    : repositoryProblem(props.form.repository) ||
      projectProblem(props.form.projectFolder) ||
      // GitHub said so without a token. After that one can be saved, so asking again is fine.
      (props.model.privateMissing && !props.model.error) ||
      (props.update && !props.form.commit)
)
// A refused file is forgotten with the next step.
watch(
  () => [props.form.source, props.form.file, props.model.busy],
  () => (invalid.value = '')
)
watch(
  () => fileIdentity(props.form),
  () => {
    // A detected Python version belongs to this result. Editing the inputs invalidates it.
    if (props.form.type === 6 && props.model.result?.identity === fileIdentity(props.form)) return
    emit('reset')
  }
)
function choose(e) {
  const file = e.target.files[0]
  e.target.value = ''
  if (!file) return
  const wrong =
    !file.name.toLowerCase().endsWith('.zip') || !file.size
      ? 'Choose a non-empty ZIP archive.'
      : file.size > 100 * 1048576
        ? 'Choose a ZIP of at most 100 MiB.' + (props.form.type===5?' Leave out development packages.':'')
        : ''
  invalid.value = wrong && asText(file.name, 255) + ' · ' + wrong
  if (!invalid.value) {
    if (u.value) emit('cancelUpload')
    emit('upload', file)
  }
}
</script>
<template>
  <div class="filesForm">
    <p v-if="model.loading">Reading project…</p>
    <template v-else>
      <fieldset :disabled="model.busy || !!model.locked">
        <template v-if="edited">
          <h2>Your changes in the working copy</h2>
          <p>Visitors get these files after you press Deploy.</p>
        </template>
        <template v-else-if="!zip">
          <RepositoryFields v-if="!update" :form="form" />
          <template v-else>
            <h2>{{ form.repository }} · {{ form.branch || 'Default branch' }}</h2>
            <div class="taskRow taskGap">
              <UButton
                variant="link"
                class="btn"
                :disabled="model.refreshing"
                :loading="model.refreshing"
                @click="$emit('refresh')"
                >Check for changes</UButton
              ><small>{{ checkedTime(model.checked) }}</small>
            </div>
            <p v-if="model.checked && !model.commits.some((c) => !c.online)">No changes since the version that is online.</p>
            <div class="commitList">
              <label v-for="c in model.commits.filter((c) => !c.online).slice(0, 100)" :key="c.id">
                <input type="radio" v-model="form.commit" :value="c.id" name="commit" />
                <span
                  >{{ c.message }}<small>{{ c.shortId }} · {{ c.author }} · {{ utcTime(c.at) }}</small></span
                >
              </label>
            </div>
          </template>
          <p v-if="model.privateMissing" class="banner">
            GitHub does not show private repositories without a token.
            <UButton
              class="link"
              variant="link"
              @click="$emit('addToken', 'github', ownerOf(form.repository))"
              >Add GitHub token</UButton
            >
          </p>
        </template>
        <template v-else>
          <label class="flowUpload"
            ><Icon name="cloud-upload" :size="24" /><strong>{{ asText(form.file, 255) || 'Choose a ZIP archive' }}</strong
            ><input type="file" accept=".zip" aria-label="Choose ZIP archive" @change="choose"
          /></label>
          <small>Up to 100 MiB. Sent only to your server. Removed after 24 hours if you do not use it.</small>
          <p v-if="invalid" class="red" role="alert">{{ invalid }}</p>
          <p v-if="u?.error" class="red" role="alert">{{ u.error.message || u.error }}</p>
          <div v-if="u" class="taskGap">
            <div
              class="flowTrack"
              role="progressbar"
              aria-label="Upload"
              :aria-valuenow="u.sent"
              :aria-valuemax="u.size"
            >
              <div :style="{ width: (u.sent / u.size) * 100 + '%' }" />
            </div>
            <div class="taskRow">
              <small>{{ fileSize(u.sent) }} of {{ fileSize(u.size) }}</small>
              <template v-if="u.state === 'lost'"
                ><span v-if="!u.error">Connection lost.</span>
                <UButton class="link" variant="link" @click="$emit('upload')">Continue</UButton></template
              >
              <UButton class="link" variant="link" @click="$emit('cancelUpload')">{{
                u.state === 'done' ? 'Remove ZIP' : 'Cancel'
              }}</UButton>
            </div>
          </div>
        </template>
        <UButton
          ref="retry"
          v-if="!model.busy"
          variant="link"
          class="btn taskGap"
          :disabled="!!problem || model.refreshing"
          @click="$emit('check')"
          ><Icon name="files" :size="16" />{{
            model.error || model.result ? 'Check again' : 'Check files'
          }}</UButton
        >
      </fieldset>
      <FileCheck
        :model="model" :type="form.type" :start-command="form.startCommand"
        :warning="update ? '' : startWarning(model.result, form)"
        @stop="$emit('stop')"
        @add-token="(...args) => $emit('addToken', ...args)"
        @add-variables="$emit('addVariables', $event)"
      />
    </template>
  </div>
</template>
<style scoped>
.filesForm {
  overflow-wrap: anywhere;
  min-width: 0;
}
.commitList {
  max-height: 250px;
  overflow: auto;
}
.commitList label {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 0;
  border-bottom: 1px solid var(--line);
  margin: 0;
  cursor: pointer;
}
.commitList input {
  flex: none;
  accent-color: var(--action);
}
.commitList span {
  min-width: 0;
  overflow-wrap: anywhere;
}
.filesForm fieldset {
  min-width: 0;
}
</style>
