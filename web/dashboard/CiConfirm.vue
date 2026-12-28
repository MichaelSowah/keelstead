<script setup>
import TaskDialog from './TaskDialog.vue'
import OperatorFields from './OperatorFields.vue'
import { submitted } from './access.js'
defineProps({ dialog: Object, sample: Boolean })
defineEmits(['submit', 'close'])
</script>
<template>
  <TaskDialog
    :title="dialog.title"
    :busy="dialog.busy"
    :error="dialog.error"
    :submit="dialog.submit"
    :done="dialog.done"
    @submit="$emit('submit', submitted($event))"
    @close="$emit('close')"
  >
    <p>{{ dialog.site }} · {{ dialog.text }}</p>
    <OperatorFields v-if="dialog.password" :sample="sample" />
  </TaskDialog>
</template>
