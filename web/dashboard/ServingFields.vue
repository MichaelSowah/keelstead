<script setup>
import { computed } from 'vue'
import { runtimeProblem, runtimeLabels, servingChanges } from './runtime.js'
const props = defineProps({ active: Object, changes: Object, disabled: Boolean, note: String, proxy: Boolean })
const emit = defineEmits(['change'])
const current = computed(() => ({ ...props.active, ...props.changes }))
function change(k, value) {
  const changes = { ...props.changes }
  if (String(props.active[k]) === value) delete changes[k]
  else changes[k] = k === 'port' && value ? Number(value) : value
  emit('change', changes)
}
</script>
<template>
  <details class="taskGap">
    <summary>Advanced settings</summary>
    <p class="taskHint">
      {{ disabled ? note || 'Not connected yet' : 'Change these only if the new image needs it.' }}
    </p>
    <div class="taskGrid">
      <label v-for="key in proxy ? ['healthPath'] : ['port', 'healthPath']" :key="key"
        >{{ runtimeLabels[key] }}
        <input
          class="taskInput"
          :aria-label="runtimeLabels[key]"
          :type="key === 'port' ? 'number' : 'text'"
          :disabled="disabled"
          :value="current[key]"
          @input="change(key, $event.target.value)"
        />
        <span class="red" role="alert" v-if="!disabled && runtimeProblem(key, current[key])">{{
          runtimeProblem(key, current[key])
        }}</span>
      </label>
    </div>
  </details>
  <p v-if="servingChanges(active, current).length" class="taskReview" role="status">
    Review · {{ proxy ? '' : 'Port ' + current.port + ' · ' }}Health path {{ current.healthPath }}
  </p>
</template>
