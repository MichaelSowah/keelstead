<script setup>
import CommandList from './CommandList.vue'
import CommandInput from './CommandInput.vue'
import { line, laravelMigration } from './commands.js'
const props = defineProps({ node: Boolean, modelValue: Object, inspect: Function, noDatabase: Boolean })
const emit = defineEmits(['update:modelValue'])
function preset() {
  emit('update:modelValue', {
    ...props.modelValue,
    migration: line(laravelMigration, 15),
    ...(props.modelValue.fileCommands?.length === 0
      ? { fileCommands: [line('php artisan package:discover')] }
      : {})
  })
}
</script>
<template>
  <div>
    <p v-if="node" class="taskHint">Run the program directly, for example node dist/migrate.js. The Node.js image for files has no npm or npx.</p>
    <p v-else class="taskHint">One command per line. There is no shell. For pipes, write <code>sh -c '…'</code>.</p>
    <p class="taskHint">Commands are stored as plain text. Put passwords in environment variables.</p>
    <CommandList :node="node"
      v-if="modelValue.fileCommands"
      files
      :rows="modelValue.fileCommands"
      :inspect="inspect"
      @change="emit('update:modelValue', { ...modelValue, fileCommands: $event })"
    />
    <div v-else class="taskReview">
      <strong>Commands that create files</strong>
      <p>Only for sites from files. Run these commands while you build the image.</p>
    </div>
    <fieldset :disabled="noDatabase">
      <CommandInput :node="node"
        :model-value="modelValue.migration"
        :inspect="inspect"
        label="Migration command"
        optional
        :max="60"
        @update:model-value="emit('update:modelValue', { ...modelValue, migration: $event })"
      />
      <UButton v-if="!node" class="link" variant="link" @click="preset">Use Laravel preset</UButton>
    </fieldset>
    <small v-if="noDatabase">A migration needs a database managed by Keelstead.</small>
    <CommandList :node="node"
      :rows="modelValue.commands"
      :inspect="inspect"
      @change="emit('update:modelValue', { ...modelValue, commands: $event })"
    />
    <div class="taskReview">
      <p>Saving runs nothing.</p>
      <p>Commands must be safe to run again. After a failure, all of them start from the first.</p>
      <p>
        {{
          modelValue.fileCommands
            ? 'Only the listed writable folders can change.'
            : 'The image is read-only. A command that creates files, such as a cache, belongs in your image build.'
        }}
      </p>
    </div>
  </div>
</template>
