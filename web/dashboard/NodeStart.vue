<script setup>
import { computed } from 'vue'
import { nodeCommandError } from './nodeBuild.js'
const props = defineProps({ modelValue: String, result: Object, image: Boolean, disabled: Boolean })
defineEmits(['update:modelValue'])
const error = computed(() => props.image ? '' : nodeCommandError(props.modelValue, props.result))
</script>
<template>
  <div class="taskField">
    <label>Start command
      <UInput variant="none" class="controlField" :model-value="image ? '' : modelValue"
        :placeholder="image ? 'Set by the image' : 'node server.js'" :disabled="image || disabled"
        :required="!image" @update:model-value="$emit('update:modelValue', $event)" />
    </label>
    <small v-if="image">Set by the image</small>
    <template v-else>
      <small>One program and its arguments. No shell, npm or npx.</small>
      <small v-if="error && (modelValue || result)" class="red" role="alert">{{ error }}</small>
      <div v-if="result?.npmStart && modelValue !== result.npmStart" class="taskRow">
        <code>{{ result.npmStart }}</code>
        <UButton variant="link" class="link" :disabled="disabled" @click="$emit('update:modelValue', result.npmStart)">Use this command</UButton>
      </div>
    </template>
  </div>
</template>
