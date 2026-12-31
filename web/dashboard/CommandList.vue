<script setup>
import { nextTick, ref } from 'vue'
import { line } from './commands.js'
import CommandInput from './CommandInput.vue'
const props = defineProps({ program: Object, rows: Array, files: Boolean, inspect: Function })
const emit = defineEmits(['change'])
const box = ref()
function change(index, value, to) {
  const rows = [...props.rows]
  if (to != null) rows.splice(to, 0, ...rows.splice(index, 1))
  else rows.splice(index, 1, ...(value ? [value] : []))
  emit('change', rows)
  if (value && index < props.rows.length) return
  nextTick(() => box.value.querySelectorAll('input[type=text]')[to ?? index]?.focus())
}
</script>
<template>
  <section ref="box">
    <h3 class="taskGap">
      {{ files ? 'Commands that create files' : 'Commands that change data' }} · {{ rows.length }} of 10
    </h3>
    <template v-if="files">
      <p class="taskHint">
        They run before the new version starts, and again after changed variables or a rollback that rebuilds
        the folders. They must not change data.
      </p>
      <p class="taskHint">They have no internet access. Your database works.</p></template
    >
    <p v-else class="taskHint">They run once for each deployment.</p>
    <p v-if="!rows.length" class="taskHint">{{ files ? 'No file commands.' : 'No deploy commands.' }}</p>
    <div v-for="(cmd, i) in rows" class="deployLine" :key="i">
      <CommandInput :program="program"
        :model-value="cmd"
        :label="(files ? 'File command ' : 'Command ') + (i + 1)"
        :inspect="inspect"
        :max="30"
        @update:model-value="change(i, $event)"
      />
      <div class="taskRow">
        <UButton
          v-for="[action, offset] in [
            ['Move up', -1],
            ['Move down', 1],
            ['Remove', 0]
          ]"
          class="link"
          variant="link"
          :class="{ red: !offset }"
          :disabled="i + offset < 0 || i + offset >= rows.length"
          :aria-label="action + (files ? ' file' : '') + ' command ' + (i + 1)"
          @click="change(i, null, offset ? i + offset : null)"
          >{{ action }}</UButton
        >
      </div>
    </div>
    <UButton
      class="btn taskGap"
      variant="link"
      :disabled="rows.length >= 10"
      @click="change(rows.length, line())"
      ><Icon name="plus" />{{ files ? 'Add file command' : 'Add command' }}</UButton
    >
  </section>
</template>
