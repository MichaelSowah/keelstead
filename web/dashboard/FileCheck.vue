<script setup>
import { computed } from 'vue'
import { checkSteps, fileRefusal, fileSize } from './project.js'
import CopyCommand from './CopyCommand.vue'
const props = defineProps({ model: Object })
defineEmits(['stop', 'addVariables', 'addToken', 'retry'])
const r = computed(() => props.model.result)
const e = computed(() => props.model.error)
</script>
<template>
  <div class="projectCheck taskGap" aria-live="polite">
    <div v-if="model.busy" class="taskReview">
      <p class="taskRow" v-for="(name, i) in checkSteps">
        <Icon
          :name="model.step > i ? 'circle-check' : model.step === i ? 'loader' : 'circle'"
          :class="{ spin: model.step === i }"
          :size="16"
        />{{ name }}
      </p>
      <div class="taskRow taskGap">
        <small>This continues on the server.</small
        ><UButton variant="link" class="btn" @click="$emit('stop')">Stop</UButton>
      </div>
    </div>
    <div v-else-if="e" class="taskReview" role="alert">
      <p class="red">{{ fileRefusal(e) || e.message }}</p>
      <CopyCommand v-if="e.command" :command="e.command" />
      <template v-if="e.output">
        <pre>{{ e.output.split('\n').slice(-3).join('\n') }}</pre>
        <details>
          <summary>Show all</summary>
          <pre>{{ e.output }}</pre>
        </details></template
      >
      <p>Your site is unchanged.</p>
      <UButton
        v-if="['package_access', 'host_blocked'].includes(e.code)"
        variant="link"
        class="link"
        @click="$emit('addToken', 'composer', e.host, e.code === 'host_blocked')"
        >{{ e.code === 'host_blocked' ? 'Allow this host' : 'Add secret' }}</UButton
      >
      <UButton
        v-if="e.code === 'token_refused'"
        variant="link"
        class="link"
        @click="$emit('addToken', 'github', e.owner)"
        >Replace token</UButton
      >
    </div>
    <div v-else-if="r" class="taskReview">
      <div class="taskRow">
        <Icon name="circle-check" :size="18" /><strong>Files checked</strong
        >{{ r.count.toLocaleString() }} files · {{ fileSize(r.bytes) }}
      </div>
      <p v-if="r.commit">
        <code>{{ r.commit.shortId }}</code> · {{ r.commit.message }} · {{ r.commit.author }} ·
        {{ r.commit.at }} UTC
      </p>
      <p v-else>{{ r.file }}</p>
      <p>PHP packages · {{ r.vendor ? 'Sent with the files' : 'Installed by Composer: ' + r.packages }}</p>
      <p v-if="r.migrations?.length">New migration files · {{ r.migrations.join(', ') }}</p>
      <p v-if="r.assets_missing" class="banner">
        package.json has a build script, but no built files were found. npm does not run on this server. Build
        on your computer or in CI and send the result.
      </p>
      <details v-if="r.left_out?.length">
        <summary>Left out · {{ r.left_out.length }}</summary>
        {{ r.left_out.join(', ') }}
      </details>
      <p v-if="r.plugins_skipped?.length">
        Composer plugins and scripts do not run here: {{ r.plugins_skipped.join(', ') }}
      </p>
      <p v-if="r.submodules">This project uses Git submodules. Their files are missing.</p>
      <p v-if="r.lfs">This project uses Git LFS. Its large files are missing.</p>
      <p v-if="r.variables_missing?.length">
        Named in .env.example, but not set for this site: {{ r.variables_missing.join(', ') }}
        <UButton variant="link" class="link" @click="$emit('addVariables', r.variables_missing)"
          >Add variables</UButton
        >
      </p>
    </div>
    <p v-else-if="model.stopped">Check stopped. Your site is unchanged.</p>
  </div>
</template>
<style scoped>
.projectCheck {
  overflow-wrap: anywhere;
}
.projectCheck pre {
  white-space: pre-wrap;
  max-height: 15em;
  overflow: auto;
}
</style>
