<script setup>
import { nextTick, ref } from 'vue'
import CommandInput from './CommandInput.vue'
import { line, laravelMigration } from './commands.js'
const props = defineProps({ modelValue: Object, inspect: Function, noDatabase: Boolean })
const emit = defineEmits(['update:modelValue'])
const box = ref()
function change(index, value, to) {
  const commands = [...props.modelValue.commands]
  if (to != null) commands.splice(to, 0, ...commands.splice(index, 1))
  else commands.splice(index, 1, ...(value ? [value] : []))
  emit('update:modelValue', { ...props.modelValue, commands })
  if (value && index < props.modelValue.commands.length) return
  nextTick(() => box.value?.querySelectorAll('.deployLine input[type=text]')[to ?? index]?.focus())
}
</script>
<template>
  <div ref="box">
    <p class="taskHint">One command per line. There is no shell. For pipes, write <code>sh -c '…'</code>.</p>
    <p class="taskHint">Commands are stored as plain text. Put passwords in environment variables.</p>
    <fieldset :disabled="noDatabase">
      <CommandInput
        :model-value="modelValue.migration"
        :inspect="inspect"
        label="Migration command"
        optional
        :max="60"
        @update:model-value="emit('update:modelValue', { ...modelValue, migration: $event })"
      />
      <UButton
        class="link"
        variant="link"
        @click="emit('update:modelValue', { ...modelValue, migration: line(laravelMigration, 15) })"
        >Use Laravel preset</UButton
      >
    </fieldset>
    <small v-if="noDatabase">A migration needs a database managed by Keelstead.</small>
    <h3 class="taskGap">Deploy commands · {{ modelValue.commands.length }} of 10</h3>
    <p v-if="!modelValue.commands.length" class="taskHint">No deploy commands.</p>
    <div class="deployLine" v-for="(cmd, i) in modelValue.commands" :key="i">
      <CommandInput
        :model-value="cmd"
        :inspect="inspect"
        :label="'Command ' + (i + 1)"
        :max="30"
        @update:model-value="change(i, $event)"
      />
      <div class="taskRow">
        <UButton class="link" variant="link" :disabled="i === 0" :aria-label="'Move up command ' + (i + 1)" @click="change(i, null, i - 1)"
          >Move up</UButton
        >
        <UButton
          class="link"
          variant="link"
          :disabled="i === modelValue.commands.length - 1"
          :aria-label="'Move down command ' + (i + 1)"
          @click="change(i, null, i + 1)"
          >Move down</UButton
        >
        <UButton class="link red" variant="link" :aria-label="'Remove command ' + (i + 1)" @click="change(i, null)">Remove</UButton>
      </div>
    </div>
    <UButton
      class="btn taskGap"
      variant="link"
      :disabled="modelValue.commands.length >= 10"
      @click="change(modelValue.commands.length, line())"
      ><Icon name="plus" /> Add command</UButton
    >
    <div class="taskReview">
      <p>They run once with every new version. Saving runs nothing.</p>
      <p>Commands must be safe to run again. After a failure, all of them start from the first.</p>
      <p>
        The image is read-only. A command that creates files, such as a cache, belongs in your image build.
      </p>
    </div>
  </div>
</template>
