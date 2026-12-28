<script setup>
import LockNotice from './LockNotice.vue'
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
    :disabled="!!dialog.locked"
    :error="dialog.error"
    :submit="dialog.submit"
    :done="dialog.done"
    @submit="$emit('submit', submitted($event))"
    @close="$emit('close')"
  >
    <LockNotice :model="dialog" />
    <p>{{ dialog.site }} · {{ dialog.text }}</p>
    <p v-if="dialog.noBackup" class="banner taskGap">{{ dialog.noBackup }}</p>
    <fieldset v-if="dialog.password" :disabled="!!dialog.locked">
      <OperatorFields :sample="sample" />
    </fieldset>
  </TaskDialog>
</template>
