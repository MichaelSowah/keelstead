<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import RollbackRecovery from './RollbackRecovery.vue'
import TaskDialog from './TaskDialog.vue'
import AccessSecrets from './AccessSecrets.vue'
import FileCheck from './FileCheck.vue'
import { phpVersions } from './project.js'
import { useDashboard } from './context.js'
const { s } = useDashboard()
const p = computed(() => s.projects)
function enable() {
  s.access.open('enable')
}
const check = computed(() => p.value?.versionDialog?.model)
// A refused deployment leaves the same button for the next try.
const dialog = ref()
watch(
  () => check.value?.applyError,
  (error) => error && nextTick(() => dialog.value?.focus())
)
function apply(stage) {
  const m = check.value
  if (!m || m.busy || m.locked || m.applying) return
  if (m.result) p.value.apply(stage, { prepared: m.result.id })
  else m.check()
}
function variables(a, names) {
  p.value.versionDialog = null
  p.value.addVariables(a, names)
}
</script>
<template>
  <template v-if="p">
    <TaskDialog
      v-if="p.versionDialog"
      ref="dialog"
      :title="p.versionDialog.a.kind+' version'"
      :busy="check.applying"
      :disabled="!!check.locked || check.busy"
      :error="check.applyError"
      :done="p.versionDialog.model.done"
      :submit="p.versionDialog.model.result ? 'Deploy' : 'Check files'"
      @close="p.versionDialog = null"
      @submit="apply(false)"
    >
      <p>{{ p.versionDialog.a.name }} · Prepare the same files with this {{p.versionDialog.a.kind}} image.</p>
      <p v-if="p.versionDialog.a.type===6">Keelstead installs the packages again for this version of Python.</p>
      <label class="taskField"
        >{{p.versionDialog.a.kind}} version<select
          class="taskInput"
          v-model="p.versionDialog.form.version"
          :disabled="check.busy || check.applying || !!check.locked"
          @change="p.versionDialog.model.reset"
        >
          <option v-for="v in p.versionDialog.versions || phpVersions">{{ v }}</option>
        </select></label
      >
      <FileCheck
        :model="p.versionDialog.model" :type="p.versionDialog.a.type"
        @stop="p.versionDialog.model.stop"
        @add-token="p.open"
        @add-variables="variables(p.versionDialog.a, $event)"
      />
      <UButton
        v-if="p.versionDialog.model.result"
        class="btn taskGap"
        variant="link"
        :disabled="check.applying || !!check.locked"
        @click="apply(true)"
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
    <RollbackRecovery v-if="p.recovery" :model="p.recovery" @empty="p.empty()" @close="p.recovery = null" />
  </template>
</template>
