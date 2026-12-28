<script setup>
import { tail, states } from './commands.js'
import CopyCommand from './CopyCommand.vue'
defineProps({ result: Object })
defineEmits(['backup'])
</script>
<template>
  <div v-if="result?.commands?.length || result?.ci_skipped_commands" class="commandResults taskGap">
    <p v-if="result.ci_skipped_commands" class="banner">This version came from CI. Commands did not run.</p>
    <template v-for="(r, i) in result.commands" :key="i">
      <div class="taskLine">
        <div class="taskRow">
          <strong>{{ r.fileCommand?'File command '+r.position:r.migration ? 'Migration' : 'Command ' + (r.position || i + 1) }}</strong
          >{{ states[r.state] }} · Exit {{ r.exitCode ?? '—' }} · {{ r.duration ?? '—' }}
        </div>
        <code>{{ r.text }}</code>
        <p v-if="r.state === 'program_missing'" class="red">
          {{ r.words[0] }} is not in this image. Nothing was changed.
        </p>
        <p v-if="r.state === 'command_unknown'" class="red">
          The result is unknown because the server stopped. Check your database, then try again.
        </p>
        <p v-if="['command_failed', 'command_timeout'].includes(r.state)" class="red">
          {{ r.fileCommand?'File command '+r.position:r.migration ? 'Migration' : 'Command ' + r.position }}
          {{
            r.state === 'command_timeout' ? 'reached the time limit' : 'failed with exit code ' + r.exitCode
          }}. {{ result.creating ? 'The site did not go online.' : 'The old version is still online.' }}
          {{
            result.commands.some((c) => c.migration && c.state !== 'skipped')
              ? 'What the migration changed stays in the database.'
              : 'Any changes already made stay in place.'
          }}
        </p>
        <details v-if="r.output">
          <summary>Output</summary>
          <small v-if="r.outputCut">Only the last part is kept.</small>
          <CopyCommand :command="tail(r.output)" />
        </details>
      </div>
    </template>
    <UButton
      v-if="result.backupID && result.commands?.length"
      class="link"
      variant="link"
      @click="$emit('backup')"
      >Open backup #{{ result.backupID }}</UButton
    >
  </div>
</template>
<style scoped>
code,
:deep(.command code) {
  overflow-wrap: anywhere;
  white-space: pre-wrap;
  min-width: 0;
}
</style>
