<script setup>
import { ref, computed, watch } from 'vue'
import LockNotice from './LockNotice.vue'
import RepositoryFields from './RepositoryFields.vue'
import OperatorFields from './OperatorFields.vue'
import { submitted } from './access.js'
import { repositoryProblem, projectProblem } from './project.js'
const props = defineProps({ project: Object, model: Object, sample: Boolean })
const emit = defineEmits(['save', 'edit'])
const draft = ref(null)
watch(
  () => props.model?.done,
  (done) => {
    if (done) draft.value = null
  }
)
const problem = computed(
  () =>
    draft.value.source === 'git' &&
    (repositoryProblem(draft.value.repository) || projectProblem(draft.value.projectFolder))
)
function edit() {
  emit('edit')
  const { source, branch, repository, projectFolder } = props.project
  draft.value = { source, branch, repository, projectFolder }
}
function save(e) {
  if (!problem.value && props.model && !props.model.locked && !props.model.busy)
    emit('save', { ...draft.value, ...submitted(e) })
}
</script>
<template>
  <section class="pad">
    <LockNotice :model="model" />
    <div class="taskRow">
      <strong>Release source</strong>
      <UButton
        v-if="!draft"
        variant="link"
        class="btn smallbtn"
        :disabled="!project || !model || !!model.locked || model.loading"
        @click="edit"
        >Edit{{ project && !model ? ' · Not connected yet' : '' }}</UButton
      >
    </div>
    <p v-if="!project">A site made from an image stays one. Create a new site to use files.</p>
    <p v-else-if="model?.loading">Reading source…</p>
    <form v-else-if="draft && model" @submit.prevent="save">
      <fieldset :disabled="model.busy || !!model.locked">
        <label class="taskField"
          >Source<select class="taskInput" v-model="draft.source">
            <option value="git">GitHub</option>
            <option value="files">Upload files</option>
          </select></label
        >
        <RepositoryFields v-if="draft.source === 'git'" :form="draft" />
        <p class="taskReview">
          The next deployment uses the new source. The version that is online does not change.
        </p>
        <OperatorFields :sample="sample" />
        <p v-if="model.error" role="alert" class="red">{{ model.error }}</p>
        <div class="taskRow taskGap">
          <UButton
            variant="link"
            class="primary"
            type="submit"
            :loading="model.busy"
            :disabled="!!problem || model.busy"
            >Save source</UButton
          ><UButton variant="link" class="btn" :disabled="model.busy" @click="draft = null">Cancel</UButton>
        </div>
      </fieldset>
    </form>
    <template v-else
      ><p>
        {{
          project.source === 'git'
            ? [project.repository, project.branch || 'Default branch', project.projectFolder]
                .filter(Boolean)
                .join(' · ')
            : 'Upload files · ZIP'
        }}
      </p>
      <p v-if="model?.done" role="status">{{ model.done }}</p></template
    >
  </section>
</template>
