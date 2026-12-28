<script setup>
import TaskDialog from './TaskDialog.vue'
import AccessSecrets from './AccessSecrets.vue'
import FileCheck from './FileCheck.vue'
import { phpVersions } from './project.js'
import { useDashboard } from './context.js'
const { s, go } = useDashboard()
const p = s.projects
function enable() {
  s.access.open('enable')
}
function variables(a) {
  p.versionDialog = null
  go('Settings', a, 'Environment')
}
</script>
<template>
  <template v-if="p">
    <TaskDialog
      v-if="p.versionDialog"
      title="PHP version"
      :busy="p.versionDialog.model.busy"
      :done="p.versionDialog.model.done"
      :submit="p.versionDialog.model.result ? 'Deploy' : 'Check files'"
      @close="p.versionDialog = null"
      @submit="p.versionDialog.model.result ? p.apply(false) : p.versionDialog.model.check()"
    >
      <p>{{ p.versionDialog.a.name }} · Prepare the same files with this PHP image.</p>
      <label class="taskField"
        >PHP version<select
          class="taskInput"
          v-model="p.versionDialog.form.version"
          :disabled="p.versionDialog.model.busy"
          @change="p.versionDialog.model.reset"
        >
          <option v-for="v in phpVersions">{{ v }}</option>
        </select></label
      >
      <FileCheck
        :model="p.versionDialog.model"
        @stop="p.versionDialog.model.stop"
        @add-token="p.open"
        @add-variables="variables(p.versionDialog.a)"
      />
      <UButton v-if="p.versionDialog.model.result" class="btn taskGap" variant="link" @click="p.apply(true)"
        >Try in staging</UButton
      >
    </TaskDialog>
    <AccessSecrets
      v-if="p.dialog && !s.access?.dialog"
      :dialog="p.dialog"
      :enabled="s.access?.enabled"
      :sample="!s.live"
      @close="p.dialog = null"
      @submit="p.submit"
      @enable="enable"
    />
    <TaskDialog
      v-if="p.recovery"
      title="Rollback stopped"
      submit="Start with empty folders"
      @submit="p.empty()"
      @close="p.recovery = null"
    >
      <p>Your site is unchanged. The old version could not make its files again.</p>
      <pre>{{ p.recovery.output }}</pre>
    </TaskDialog>
  </template>
</template>
