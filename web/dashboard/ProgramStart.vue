<script setup>
import { selectedProgram } from './programs.js'
import { computed } from 'vue'
const props = defineProps({ program: Object, modelValue: String, result: Object, image: Boolean, disabled: Boolean })
defineEmits(['update:modelValue'])
const error = computed(() => props.image ? '' : props.program.validate(props.modelValue, props.result))
const suggestion = computed(() => props.program.suggest(props.result))
</script>
<template>
  <div class="taskField">
    <label v-if="program.built && !image && result?.programs?.length > 1">Program
      <select class="taskInput" aria-label="Program" :disabled="disabled"
        :value="selectedProgram(modelValue,result)?.path || ''"
        @change="$emit('update:modelValue', './' + $event.target.value)">
        <option disabled value="">—</option>
        <option v-for="p in result.programs" :key="p.path" :value="p.path">{{p.path}}</option>
      </select>
    </label>
    <label>Start command
      <UInput variant="none" class="controlField" :model-value="image ? '' : modelValue"
        :placeholder="image ? 'Set by the image' : program.placeholder" :disabled="image || disabled"
        :required="!image" @update:model-value="$emit('update:modelValue', $event)" />
    </label>
    <small v-if="image">Set by the image</small>
    <template v-else>
      <small>{{ program.help }}</small>
      <small v-if="error && (modelValue || result)" class="red" role="alert">{{ error }}</small>
      <div v-if="suggestion && modelValue !== suggestion" class="taskRow">
        <code>{{ suggestion }}</code>
        <UButton variant="link" class="link" :disabled="disabled" @click="$emit('update:modelValue', suggestion)">Use this command</UButton>
      </div>
    </template>
  </div>
</template>
