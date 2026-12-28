<script setup>
import { repositoryProblem, projectProblem } from './project.js'
defineProps({ form: Object })
</script>
<template>
  <div class="taskGrid">
    <label class="taskField"
      >Repository<input class="taskInput" placeholder="owner/name" v-model.trim="form.repository" /><small
        class="red"
        v-if="form.repository"
        >{{ repositoryProblem(form.repository) }}</small
      ></label
    >
    <label class="taskField"
      >Branch<input class="taskInput" placeholder="Default branch" v-model.trim="form.branch" /><small
        >Leave empty for GitHub’s default branch.</small
      ></label
    >
  </div>
  <details class="taskGap" :open="!!projectProblem(form.projectFolder)">
    <summary>Advanced</summary>
    <label class="taskField"
      >Project folder<input class="taskInput" placeholder="/api" v-model.trim="form.projectFolder" /><small
        >Only if the project is not at the top of the repository.</small
      ><small class="red">{{ projectProblem(form.projectFolder) }}</small></label
    >
  </details>
</template>
