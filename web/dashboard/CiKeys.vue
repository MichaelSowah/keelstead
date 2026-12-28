<script setup>
import { ciState } from './ci.js'
import CopyCommand from './CopyCommand.vue'
defineProps({ keys: Array, sites: Array, busy: Boolean, shown: String })
defineEmits(['open', 'discard', 'stop', 'allow'])
</script>
<template>
  <p v-if="!keys.length" class="taskHint">No keys yet.</p>
  <article v-for="k in keys" :key="k.id" class="taskLine">
    <div class="taskRow">
      <UButton v-if="sites" variant="link" class="link" @click="$emit('open', k.site)">{{
        k.site.name
      }}</UButton>
      <strong>{{ k.name }}</strong>
      <span :class="{ green: k.state === 'active' }">{{ ciState(k) }}</span>
      <UButton
        v-if="k.state === 'waiting'"
        class="btn smallbtn"
        variant="link"
        :disabled="busy"
        @click="$emit('discard', k)"
        >Discard</UButton
      >
      <UButton
        v-else-if="k.state === 'stopped'"
        class="btn smallbtn"
        variant="link"
        :disabled="busy"
        @click="$emit('allow', k)"
        >Allow again</UButton
      >
      <UButton v-else class="btn smallbtn" variant="link" :disabled="busy" @click="$emit('stop', k)"
        >Stop</UButton
      >
    </div>
    <small class="taskHint">{{ k.fingerprint }} · Last use {{ k.lastUse || 'Never' }}</small>
    <template v-if="k.state === 'waiting'">
      <p>Ends by itself at {{ k.endsAt }}.</p>
      <CopyCommand v-if="!sites && k.manual && shown !== k.id && k.install" :command="k.install" />
      <p v-if="!sites && shown !== k.id && !k.manual">
        The private key cannot be shown again. Discard this key and make a new one.
      </p>
    </template>
    <details v-if="!sites && k.state !== 'waiting' && k.remove">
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
