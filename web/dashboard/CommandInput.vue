<script setup>
import { computed } from 'vue'
import { lineError, words } from './commands.js'
const props = defineProps({ node: Boolean,
  modelValue: Object,
  label: String,
  optional: Boolean,
  max: Number,
  inspect: Function
})
const emit = defineEmits(['update:modelValue'])
const error = computed(() => lineError(props.modelValue, props.max, props.optional))
function update(change) {
  const next = { ...props.modelValue, ...change }
  next.words = words(next.text) || []
  next.missing = !!props.inspect?.(next.words[0])
  emit('update:modelValue', next)
}
// The answer of a server can come after the last key.
const missing = computed(() =>
  props.inspect ? !!props.inspect(words(props.modelValue.text)?.[0] || '') : !!props.modelValue.missing
)
</script>
<template>
  <div class="taskLine">
    <div :class="{ commandLine: max }">
      <label class="taskField"
        >{{ label }}
        <input
          type="text"
          :aria-label="label"
          class="taskInput"
          :value="modelValue.text"
          autocapitalize="none"
          spellcheck="false"
          :placeholder="node?'node dist/migrate.js':'php glueful migrate:run --force'"
          @input="update({ text: $event.target.value })"
        />
      </label>
      <label class="taskField" v-if="max"
        >Limit (minutes)<input
          type="number"
          class="taskInput"
          :aria-label="label + ' limit (minutes)'"
          :value="modelValue.limit"
          min="1"
          :max="max"
          @input="update({ limit: $event.target.valueAsNumber })"
      /></label>
    </div>
    <p class="red" role="alert" v-if="error">{{ error }}</p>
    <template v-else-if="modelValue.text.trim()">
      <div class="taskRow taskGap taskHint">
        Words <code v-for="word in modelValue.words" class="word">{{ word || "''" }}</code>
      </div>
      <p v-if="missing" class="banner">{{ modelValue.words[0] }} is not in the current version.</p>
    </template>
  </div>
</template>
<style scoped>
.commandLine {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 140px;
  gap: 10px;
}
.word {
  max-width: 100%;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
  background: var(--hover);
  border-radius: 6px;
  padding: 3px 7px;
}
@media (max-width: 620px) {
  .commandLine {
    grid-template-columns: 1fr;
    gap: 0;
  }
}
</style>
