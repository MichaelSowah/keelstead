<script setup>
import { ref, watch } from 'vue'
import LockNotice from './LockNotice.vue'
import OperatorFields from './OperatorFields.vue'
import CommandFields from './CommandFields.vue'
import { commandForm, setError } from './commands.js'
import { submitted } from './access.js'
const props = defineProps({ program: Object, model: Object, sample: Boolean, noDatabase: Boolean })
const emit = defineEmits(['save', 'edit'])
const form = ref(null)
watch(
  () => props.model?.set,
  () => {
    if (props.model) form.value = commandForm(props.model, form.value)
  },
  { immediate: true }
)
function load() {
  form.value = commandForm(props.model)
  emit('edit')
}
function save(e) {
  if (props.model.locked || setError(form.value.draft) || form.value.newer || props.model.busy) return
  const { set, migration, commands } = form.value.draft
  form.value.sent.push(form.value.draft)
  emit('save', { set, ...(form.value.draft.fileCommands?{fileCommands:form.value.draft.fileCommands}:{}),migration: migration.text.trim() ? migration : null, commands, ...submitted(e) })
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
      <LockNotice :model="model"/>
      <fieldset :disabled="model.busy || !!model.locked">
        <CommandFields :program="program" v-model="form.draft" :no-database="noDatabase" :inspect="model.inspect" />
        <OperatorFields :sample="sample" />
      </fieldset>
      <p v-if="form.newer" class="banner" role="alert">
        Someone saved other commands in the meantime.
        <UButton type="button" variant="link" class="link" @click="load">Load the saved commands</UButton>
      </p>
      <p v-if="model.error" role="alert" class="red">{{ model.error }}</p>
      <p role="status" v-if="model.done">{{ model.done }}</p>
      <UButton
        variant="link"
        class="primary taskGap"
        type="submit"
        :loading="model.busy"
        :disabled="model.busy || !!model.locked || form.newer || !!setError(form.draft)"
        >Save commands</UButton
      >
    </form>
  </div>
</template>
