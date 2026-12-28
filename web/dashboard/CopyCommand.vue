<script setup>
import { ref } from 'vue'
const props = defineProps({ disabled: Boolean, command: { type: String, required: true } })
const feedback = ref('')
async function copy() {
  try {
    await navigator.clipboard.writeText(props.command)
    feedback.value = 'Copied'
  } catch {
    feedback.value = 'Select the command to copy it manually.'
  }
}
</script>
<template>
  <div class="command">
    <code>{{ command }}</code>
    <UButton variant="link" class="link" :disabled="disabled" @click="copy"
      ><Icon name="copy" :size="15" />{{ !disabled && feedback === 'Copied' ? 'Copied' : 'Copy' }}</UButton
    >
  </div>
  <small v-if="feedback && feedback !== 'Copied'" role="status">{{ feedback }}</small>
</template>
<style scoped>
.command {
  padding: 12px;
  border-radius: 9px;
  background: var(--hover);
  margin-top: 12px;
}
.command code {
  display: block;
  user-select: all;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  background: transparent;
  color: var(--ink);
  margin: 0;
  padding: 0;
  line-height: 1.5;
}
.command button {
  margin-top: 8px;
}
</style>
