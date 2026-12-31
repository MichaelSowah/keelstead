<script setup>
import { ref, onBeforeUnmount } from 'vue'
import { generatePassword } from './wordpress.js'
defineProps({disabled:Boolean})
const field = ref()
const visible = ref(false)
const copied = ref(false)
function clear() {
  if (field.value) field.value.value = ''
  visible.value = copied.value = false
}
function generate() {
  field.value.value = generatePassword()
  copied.value = false
}
async function copy() {
  if (!field.value.value) return field.value.focus()
  try {
    await navigator.clipboard.writeText(field.value.value)
    copied.value = true
  } catch {
    field.value.select()
  }
}
onBeforeUnmount(clear)
function value() {
  return field.value?.value || ''
}
defineExpose({value,clear})
</script>
<template>
  <fieldset class="taskField" :disabled="disabled">
    <label>Administrator password
      <input class="taskInput" ref="field" :type="visible ? 'text' : 'password'" autocomplete="new-password"
        autocapitalize="none" spellcheck="false" required minlength="12" pattern=".{12,}" @input="copied=false" />
    </label>
    <div class="row wrap">
      <UButton variant="link" class="btn smallbtn" @click="generate">Generate</UButton>
      <UButton variant="link" class="link" :aria-pressed="visible" @click="visible=!visible">{{visible?'Hide':'Show'}}</UButton>
      <UButton variant="link" class="link" @click="copy">{{copied?'Copied':'Copy'}}</UButton>
    </div>
    <small>At least 12 characters.</small>
    <small>Save it now. Keelstead does not show it again.</small>
  </fieldset>
</template>
