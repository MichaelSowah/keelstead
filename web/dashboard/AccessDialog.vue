<script setup>
import { computed, ref } from 'vue'
import TaskDialog from './TaskDialog.vue'
import OperatorFields from './OperatorFields.vue'
import CopyCommand from './CopyCommand.vue'
import RegistryPanel from './RegistryPanel.vue'
import { codeMessage, submitted, validCode } from './access.js'
const props = defineProps({ model: Object, sample: Boolean })
const emit = defineEmits(['action', 'submit', 'close'])
const d = computed(() => props.model.dialog)
const titles = {
  enable: 'Turn on two-factor login',
  disable: 'Turn off two-factor login',
  verify: 'Connect your authenticator',
  add: 'Add credential',
  replace: 'Replace credential',
  remove: 'Remove credential',
  sites: 'Sites using this credential',
  registry: 'Registry credentials',
  password: 'Change password'
}
const buttons = {
  enable: 'Continue',
  verify: 'Turn on',
  disable: 'Turn off',
  add: 'Check and save',
  replace: 'Check and save',
  remove: 'Remove',
  password: 'Change password'
}
const blocked = computed(() =>
  ['credentials_stored', 'upgrade_required', 'two_factor_required'].includes(d.value.error)
)
const reg = computed(() => ['add', 'replace'].includes(d.value.kind))
const code = computed(() => reg.value || ['verify', 'disable'].includes(d.value.kind))
const registry = ref(d.value.row?.registry || '')
const owner = ref(d.value.row?.owner || '')
const username = ref(d.value.row?.username || '')
const bad = ref('')
function submit(e) {
  const data = submitted(e)
  if (code.value && !validCode(data.code)) {
    bad.value = 'Enter the six digits from your authenticator.'
    return
  }
  if (reg.value) {
    if (!/^[a-z0-9.-]+(:\d+)?$/i.test(data.registry)) {
      bad.value = 'Enter the registry host without https:// or a path.'
      return
    }
    if (data.owner && !/^[\w.-]+(\/[\w.-]+)*$/.test(data.owner)) {
      bad.value = 'Enter an owner or path without spaces.'
      return
    }
  }
  bad.value = ''
  emit('submit', d.value.kind, { ...data, id: d.value.row?.id })
}
</script>
<template>
  <TaskDialog
    :title="titles[d.kind]"
    :busy="d.busy"
    :done="d.done"
    :submit="blocked ? '' : buttons[d.kind]"
    :danger="['remove', 'disable'].includes(d.kind)"
    @submit="submit"
    @close="emit('close')"
  >
    <template v-if="d.error === 'credentials_stored'">
      <p>Remove these registry credentials and access secrets first</p>
      <p v-for="name in d.names">{{ name }}</p>
      <UButton class="link" variant="link" @click="emit('action', 'registry')">Registry credentials</UButton>
    </template>
    <CopyCommand v-else-if="d.error === 'upgrade_required'" :command="d.command" />
    <p v-else-if="d.error === 'two_factor_required'">
      Private images need two-factor login.
      <UButton class="link" variant="link" @click="emit('action', 'enable')">Turn on</UButton>
    </p>
    <RegistryPanel
      v-else-if="d.kind === 'registry'"
      v-bind="model"
      connected
      @action="(...args) => emit('action', ...args)"
    />
    <template v-else-if="d.kind === 'sites' || d.kind === 'remove'">
      <strong>{{ d.row.registry }}/{{ d.row.owner }}</strong>
      <p v-for="site in d.row.sites">{{ site }}</p>
      <p v-if="!d.row.sites.length">No sites use this credential.</p>
      <p v-if="d.kind === 'remove'">
        These sites keep running. An image that is no longer on the server cannot be downloaded again.
      </p>
    </template>
    <template v-else>
      <template v-if="d.kind === 'verify'">
        <p>Scan in your authenticator or enter the key below. The key is shown only once.</p>
        <div class="qr">
          <slot name="qr" :otpauth="d.otpauth"><span>Authenticator QR code</span></slot>
        </div>
        <CopyCommand :command="d.key" />
        <p>Server time: {{ d.serverTime }} UTC. If your phone shows another time, codes will not work.</p>
      </template>
      <p v-if="d.kind === 'enable'">Confirm your password, then connect an authenticator app.</p>
      <p v-if="d.kind === 'disable'">After this change, signing in will only require your password.</p>
      <template v-if="reg">
        <div class="taskGrid">
          <label
            >Registry<input
              class="taskInput"
              name="registry"
              v-model="registry"
              :readonly="!!d.row?.id"
              placeholder="ghcr.io"
              required
          /></label>
          <label
            >Owner or path (optional)<input
              class="taskInput"
              name="owner"
              v-model="owner"
              :readonly="!!d.row?.id"
              placeholder="acme"
          /></label>
        </div>
        <label class="taskField"
          >User name<input class="taskInput" name="username" v-model="username" required
        /></label>
        <label class="taskField"
          >Token<input
            class="taskInput"
            name="token"
            type="password"
            autocomplete="new-password"
            required
          /><small>Use a token that can only read packages.</small></label
        >
      </template>
      <label v-if="d.kind === 'password'" class="taskField"
        >New password<input
          class="taskInput"
          name="next"
          type="password"
          autocomplete="new-password"
          minlength="8"
          required
      /></label>
      <OperatorFields :sample="sample" :password="d.kind !== 'verify'" :code="code" />
      <small v-if="sample && code" class="taskHint"
        >Review code 123456 · 111111 tests a used code · 222222 tests a clock error.</small
      >
      <p v-if="bad || d.error" class="red" role="alert">
        {{
          bad ||
          (d.error === 'credential_refused'
            ? 'The registry did not accept this user name and token. Nothing was saved.'
            : codeMessage(d.error, d.seconds, d.serverTime))
        }}
      </p>
    </template>
  </TaskDialog>
</template>
<style scoped>
.qr {
  width: 200px;
  height: 200px;
  max-width: 100%;
  margin: 14px auto;
  background: white;
  color: #182139;
  display: grid;
  place-items: center;
  text-align: center;
  border: 1px solid var(--border);
  border-radius: 10px;
}
</style>
