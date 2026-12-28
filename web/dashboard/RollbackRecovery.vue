<script setup>
import TaskDialog from './TaskDialog.vue'
import LockNotice from './LockNotice.vue'
defineProps({ model: Object })
defineEmits(['empty', 'close'])
</script>
<template>
  <TaskDialog
    title="Rollback stopped"
    submit="Start with empty folders"
    :busy="model.busy"
    :error="model.error"
    :done="model.done"
    :disabled="!!model.locked"
    @submit="$emit('empty')"
    @close="$emit('close')"
  >
    <LockNotice :model="model" />
    <p>Your site is unchanged. The old version could not make its files again.</p>
    <pre>{{ model.output }}</pre>
    <p>The version starts without its cache.</p>
  </TaskDialog>
</template>
<style scoped>
pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 15em;
  overflow: auto;
}
</style>
