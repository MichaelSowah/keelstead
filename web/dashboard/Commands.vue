<script setup>
import { ref, watch } from 'vue'
import OperatorFields from './OperatorFields.vue'
import CommandFields from './CommandFields.vue'
import { setError, blankSet } from './commands.js'
import { submitted } from './access.js'
import { copy } from './rules.js'
const props = defineProps({ model: Object, sample: Boolean, noDatabase: Boolean })
const emit = defineEmits(['save', 'edit'])
const draft = ref(null)
watch(
  () => props.model?.set,
  () => {
    if (props.model)
      draft.value = {
        set: props.model.set,
        commands: copy(props.model.commands || []),
        migration: copy(props.model.migration || blankSet().migration)
      }
  },
  { immediate: true }
)
function save(e) {
  if (setError(draft.value) || props.model.busy) return
  const { set, migration, commands } = draft.value
  emit('save', { set, migration: migration.text.trim() ? migration : null, commands, ...submitted(e) })
}
</script>
<template>
  <div class="pad">
    <UButton v-if="!model" variant="link" class="btn" disabled title="Not connected yet"
      >Save commands · Not connected yet</UButton
    >
    <p v-else-if="model.loading">Reading commands…</p>
    <form v-else @submit.prevent="save" @input="emit('edit')">
      <p v-if="!model.approved" class="banner">
        Confirm these commands with your password before they run again.
      </p>
      <p v-if="model.locked" class="banner" role="status">{{ model.locked }}</p>
      <fieldset :disabled="model.busy || !!model.locked">
        <CommandFields v-model="draft" :no-database="noDatabase" :inspect="model.inspect" />
        <OperatorFields :sample="sample" />
      </fieldset>
      <p v-if="model.error" role="alert" class="red">{{ model.error }}</p>
      <p role="status" v-if="model.done">{{ model.done }}</p>
      <UButton
        variant="link"
        class="primary taskGap"
        type="submit"
        :loading="model.busy"
        :disabled="model.busy || !!model.locked || !!setError(draft)"
        >Save commands</UButton
      >
    </form>
  </div>
</template>
