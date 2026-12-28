<script setup>
import { utcTime } from './project.js'
import { ciState, ciKeyNote } from './ci.js'
import CopyCommand from './CopyCommand.vue'
defineProps({ keys: Array, server: Boolean, busy: Boolean, shown: String })
defineEmits(['open', 'discard', 'stop', 'allow'])
</script>
<template>
  <p v-if="!keys.length" class="taskHint">No keys yet.</p>
  <article v-for="k in keys" :key="k.id" class="taskLine">
    <div class="taskRow">
      <UButton v-if="server" variant="link" class="link" @click="$emit('open', k)">{{ k.siteName }}</UButton>
      <strong>{{ k.name }}</strong>
      <span :class="{ green: k.state === 'active' }">{{ ciState(k) }}</span>
      <UButton
        v-if="k.state === 'waiting'"
        class="btn smallbtn"
        variant="link"
        :disabled="busy"
        :aria-label="'Discard ' + k.name"
        @click="$emit('discard', k)"
        >Discard</UButton
      >
      <UButton
        v-else-if="k.state === 'stopped'"
        class="btn smallbtn"
        variant="link"
        :disabled="busy || k.reason === 'address_changed'"
        :aria-label="'Allow again ' + k.name"
        @click="$emit('allow', k)"
        >Allow again</UButton
      >
      <UButton
        v-else
        class="btn smallbtn"
        variant="link"
        :disabled="busy"
        :aria-label="'Stop ' + k.name"
        @click="$emit('stop', k)"
        >Stop</UButton
      >
    </div>
    <p v-if="ciKeyNote(k)">{{ ciKeyNote(k) }}</p>
    <small class="taskHint">{{ k.fingerprint }} · Last use {{ utcTime(k.lastUse) || 'Never' }}</small>
    <template v-if="k.state === 'waiting'">
      <p>Ends by itself at {{ utcTime(k.endsAt) }}.</p>
      <template v-if="!server && shown !== k.id">
        <template v-if="k.install">
          <p>Run this once as root on the server</p>
          <CopyCommand :command="k.install" />
        </template>
        <p v-if="!k.manual">
          The private key cannot be shown again. If you did not save it, discard this key and make a new one.
        </p>
      </template>
    </template>
    <details v-if="!server && k.state !== 'waiting' && k.remove">
      <summary>Remove this key from the server</summary>
      <CopyCommand :command="k.remove" />
    </details>
  </article>
</template>
<style scoped>
article {
  overflow-wrap: anywhere;
}
small,
details {
  display: block;
  margin-top: 6px;
}
</style>
