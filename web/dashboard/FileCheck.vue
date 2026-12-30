<script setup>
import LockNotice from './LockNotice.vue'
import { computed } from 'vue'
import { checkSteps, fileRefusal, fileSize, utcTime } from './project.js'
import CopyCommand from './CopyCommand.vue'
const props = defineProps({ model: Object, type: Number, warning: String })
defineEmits(['stop', 'addVariables', 'addToken', 'retry'])
const r = computed(() => props.model.result)
const notices = computed(() => r.value?.notices || {})
const e = computed(() => props.model.error)
</script>
<template>
  <div class="projectCheck taskGap">
    <LockNotice :model="model" />
    <fieldset :disabled="!!model.locked || model.applying">
      <div v-if="model.busy" class="taskReview" role="status">
        <p class="taskRow" v-for="(name, i) in type===2 ? [checkSteps[0], checkSteps[1], 'Find public folders'] : type===5 ? [checkSteps[0],checkSteps[1],'Check packages and start file'] : checkSteps">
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
        <p class="red">{{ fileRefusal(e) }}</p>
        <template v-if="e.code==='wrong_platform'">
          <ul><li v-for="pkg in e.packages" :key="pkg.name">{{pkg.name}} · {{pkg.platform}}</li></ul>
          <p>Build in CI, or on Linux with the same processor as the server.</p>
        </template>
        <p v-if="type===5 && e.code==='too_large'">Leave out development packages.</p>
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
          <Icon name="circle-check" :size="18" /><strong role="status">Files checked</strong
          >{{ r.count.toLocaleString() }} files · {{ fileSize(r.bytes) }}
        </div>
        <p v-if="r.commit">
          <code>{{ r.commit.shortId }}</code
          >{{ ['', r.commit.message, r.commit.author, utcTime(r.commit.at)].filter((x, i) => !i || x).join(' · ') }}
        </p>
        <p v-else>{{ r.file }}</p>
        <p v-if="notices.styles_missing" class="banner">.next/static is not in the build. Pages would have no styles.</p>
        <p v-if="notices.writable_code" class="banner">
          The site can change these files and run them: {{ notices.writable_code.join(', ') }}{{ r.totals?.writable_code > notices.writable_code.length ? ' …' : '' }}.
          Keep code outside writable folders.
        </p>
        <template v-if="type===2">
          <p v-if="notices.replaces_newer?.length" class="banner">{{notices.replaces_newer.join(', ')}} went online after these changes began. This version replaces its files.</p>
          <p v-if="notices.left_out?.length">Left out: {{ notices.left_out.join(', ') }}</p>
          <p v-if="notices.source_maps" class="banner">Source maps are in the build. Visitors can read your source.</p>
          <p v-if="notices.possible_secret?.length" class="banner">These files may contain secrets: {{notices.possible_secret.join(', ')}}</p>
          <p v-if="notices.missing_scripts?.length" class="banner">Scripts missing from the build: {{notices.missing_scripts.join(', ')}}</p>
          <p v-if="notices.localhost" class="banner">The start page links to localhost.</p>
        </template>
        <p v-else-if="type!==5">
          PHP packages ·
          {{ r.vendor ? 'Sent with the files' : r.packages == null ? 'None' : 'Installed by Composer: ' + r.packages }}
        </p>
        <details v-if="r.migrations?.length > 3">
          <summary>New migration files · {{ r.migrations.length }}{{ r.migrations.length >= 100 ? ' or more' : '' }}</summary>
          <ul><li v-for="name in r.migrations" :key="name">{{ name }}</li></ul>
        </details>
        <p v-else-if="r.migrations?.length">New migration files · {{ r.migrations.join(', ') }}</p>
        <p v-if="warning" class="banner">{{ warning }}</p>
        <p v-if="notices.assets_missing" class="banner">
          package.json has a build script, but no built files were found. npm does not run on this server.
          Build on your computer or in CI and send the result.
        </p>
        <details v-if="type!==2 && notices.left_out?.length">
          <summary>Left out · {{ r.totals?.left_out || notices.left_out.length }}</summary>
          {{ notices.left_out.join(', ') }}{{ r.totals?.left_out > notices.left_out.length ? ' …' : '' }}
        </details>
        <p v-if="notices.plugins_skipped?.length">
          Composer plugins and scripts do not run here: {{ notices.plugins_skipped.join(', ') }}
        </p>
        <p v-if="notices.malware_unchecked" class="banner">
          Nobody could check whether a package is known to do harm. Packagist did not answer, or a package does
          not say where it comes from.
        </p>
        <p v-if="notices.submodules">This project uses Git submodules. Their files are missing.</p>
        <p v-if="notices.lfs">This project uses Git LFS. Its large files are missing.</p>
        <p v-if="notices.variables_missing?.length">
          Named in .env.example, but not set for this site: {{ notices.variables_missing.join(', ') }}
          <UButton variant="link" class="link" @click="$emit('addVariables', notices.variables_missing)"
            >Add variables</UButton
          >
        </p>
      </div>
      <p v-else-if="model.stopped">Check stopped. Your site is unchanged.</p>
    </fieldset>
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
