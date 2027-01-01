<script setup>
import {ciReasons,ciLabel} from './ci.js'
import { tail, states } from './commands.js'
import CopyCommand from './CopyCommand.vue'
import CiPush from './CiPush.vue'
defineProps({ result: Object,ci:Boolean,denied:Boolean })
defineEmits(['backup','switch','migration'])
</script>
<template>
  <div v-if="result?.commands?.length || result?.ci_skipped_commands || result?.keyName || result?.push" class="commandResults taskGap">
    <strong v-if="result.keyName&&!result.reason">{{ciLabel(result)}}</strong>
    <div v-if="result.reason" class="banner"><strong v-if="result.keyName">CI push refused · {{ result.keyName }}. </strong>{{ciReasons[result.reason]||result.reason}}
      <UButton v-if="result.reason==='needs_operator'" class="link" variant="link" :disabled="denied" :title="denied?'Your role cannot do this.':undefined" @click="$emit('migration')">Review migration</UButton>
    </div>
    <CiPush v-if="result.push" :push="result.push" />
    <UButton v-if="result.push?.code==='migration_doubt'" class="link" variant="link" :disabled="denied" :title="denied?'Your role cannot do this.':undefined" @click="$emit('migration')">Review migration</UButton>
    <div v-if="result.ci_skipped_commands" class="banner"><template v-if="!result.keyName && !result.push">This version came from CI. </template>Data commands · Did not run. CI may not run them for this site.
      <UButton variant="link" class="link" :disabled="!ci || denied" @click="$emit('switch')">{{ci?'Let CI run saved commands':'Not connected yet'}}</UButton>
      <small v-if="denied">Your role cannot do this.</small>
    </div>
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
