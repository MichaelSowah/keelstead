<script setup>
import { ref, computed } from 'vue'
import RepositoryFields from './RepositoryFields.vue'
import OperatorFields from './OperatorFields.vue'
import { submitted } from './access.js'
import { repositoryProblem, projectProblem } from './project.js'
const props = defineProps({ project: Object, model: Object, sample: Boolean })
const emit = defineEmits(['save', 'edit'])
const draft = ref(null)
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
  if (!problem.value) emit('save', { ...draft.value, ...submitted(e) })
}
</script>
<template>
  <section class="pad">
    <div class="taskRow">
      <strong>Release source</strong>
      <UButton
        v-if="!draft || model?.done"
        variant="link"
        class="btn smallbtn"
        :disabled="!project"
        @click="edit"
        >Edit{{ !model ? ' · Not connected yet' : '' }}</UButton
      >
    </div>
    <p v-if="!project">A site made from an image stays one. Create a new site to use files.</p>
    <p v-else-if="model.loading">Reading source…</p>
    <form v-else-if="draft && !model.done" @submit.prevent="save">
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
      <p v-if="model.done" role="status">{{ model.done }}</p></template
    >
  </section>
</template>
