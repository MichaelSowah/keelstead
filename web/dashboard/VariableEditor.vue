<script setup>
import { computed, ref, nextTick } from 'vue'
import Modal from '@nuxt/ui/components/Modal.vue'
import { useDashboard } from './context.js'
import FlowSelect from './FlowSelect.vue'
import { nodeHint, reservedNodeName } from './nodeBuild.js'
import { keyError, valueError } from './siteDraft.js'

const { s } = useDashboard()
const flow = s.flow
const { site, item, removing } = flow.variable
// Nothing runs yet, so there is nothing to restart.
const idle = site.stopped || site.registered
const busy = ref(false)
const restartBlocked = computed(() => !idle && flow.deploying(site))
const name = ref(item?.name || flow.variable.names?.[0] || '')
const appKey = computed(() => site.settings['Build preset'] === 'Laravel' && name.value.trim() === 'APP_KEY')
const type = ref(item && !item.secret ? 'Setting' : 'Secret')
const value = ref(item?.value ?? '')
const empty = ref(false)
const error = ref('')
const title = computed(() => (removing ? 'Remove ' + item.name + '?' : item ? 'Edit variable' : 'Add variable'))
function close() {
  if (busy.value) return
  value.value = ''
  if (flow.closeVariable) flow.closeVariable()
  else flow.variable = null
}
async function save(restart) {
  if (busy.value || (restart && restartBlocked.value)) return
  if (flow.changeWaiting(site)) {
    error.value = 'A variable change is already waiting for this deployment. Try again when it finishes.'
    return
  }
  const key = name.value.trim()
  if (!removing) {
    if (site.type === 5 && site.project && reservedNodeName(key)) return (error.value = nodeHint)
    if (!/^[A-Za-z_][A-Za-z0-9_]{0,127}$/.test(key)) {
      error.value = 'Use up to 128 letters, numbers and underscores. Start with a letter or underscore.'
      return
    }
    if (site.vars.some((v) => v !== item && v.name === key)) {
      error.value = 'This variable already exists.'
      return
    }
    if (!value.value && !empty.value) {
      error.value = 'Enter a value or confirm an empty value.'
      return
    }
    error.value = valueError(key, value.value) || (appKey.value ? keyError(value.value) : '')
    if (error.value) return
  }
  const selection = removing
    ? { name: key }
    : {
        name: key,
        kind: appKey.value || type.value === 'Secret' ? 'secret' : 'setting',
        mode: item ? 'replace' : 'add',
        value: value.value
      }
  if (restart) selection.restart = true
  error.value = ''
  busy.value = true
  const problem = await flow.saveVariable(site, item, selection)
  busy.value = false
  // Signed out or replaced: this form is gone.
  if (!flow.variable) return
  if (problem) {
    error.value = problem.error
    return
  }
  close()
  flow.result(site, '', 'Environment')
  nextTick(() => document.querySelector('.reviewEnvironment')?.scrollIntoView({ block: 'nearest' }))
}
</script>

<template>
  <Modal
    :open="true"
    :title="title"
    :transition="false"
    :ui="{ overlay: 'ksShade', content: 'ksModal' }"
    @update:open="(open) => !open && close()"
  >
    <template #content>
      <form class="dialog variableEditor" autocomplete="off" @submit.prevent="save(!idle)">
        <div class="between">
          <h2>{{ title }}</h2>
          <UButton variant="link" class="ic" aria-label="Close" @click="close"><Icon name="x" /></UButton>
        </div>
        <template v-if="!removing">
          <p v-if="flow.variable.names?.length">Missing variables · {{ flow.variable.names.join(', ') }}</p>
          <label
            >Name<UInput
              v-model="name"
              :readonly="!!item"
              class="controlField"
              variant="none"
              placeholder="MAIL_PASSWORD"
          /></label>
          <FlowSelect
            v-if="!appKey"
            v-model="type"
            :disabled="item?.secret"
            :items="['Secret', 'Setting']"
            label="Type"
          />
          <label
            >Value<UInput
              class="controlField"
              v-model="value"
              @input="empty = false"
              variant="none"
              :type="appKey || type === 'Secret' ? 'password' : 'text'"
              autocomplete="new-password"
              :placeholder="s.live ? '' : 'Sample value only'"
          /></label>
          <small v-if="item?.from">Filled from {{ item.from }} of the site’s database. A value you enter here replaces that.</small>
          <small v-else-if="item?.hidden">This older value is hidden. Enter it again to make it visible.</small>
          <small v-else-if="item?.secret">Enter a replacement. The current secret stays hidden.</small>
          <small>One line, up to 16 KiB in UTF-8.</small>
          <UCheckbox v-if="!value && !appKey" v-model="empty" label="Save an empty value" />
        </template>
        <p v-if="error" role="alert" class="red">{{ error }}</p>
        <p v-if="appKey || (site.settings['Build preset'] === 'Laravel' && item?.name === 'APP_KEY')">
          Changing the encryption key can prevent Laravel from reading previously encrypted data.
        </p>
        <slot name="password" />
        <p v-if="restartBlocked" id="restart-blocked" role="status">
          A deployment is running for {{ site.name }}. Save for later waits for it to finish. You can restart
          afterwards.
        </p>
        <p v-else>
          {{
            site.registered
              ? 'Changes take effect with the first deployment.'
              : site.stopped
              ? 'Changes take effect the next time you start this site.'
              : 'Restart ' + site.name + ' to apply all saved changes, or save now and restart later.'
          }}
        </p>
        <div class="end wrap">
          <UButton
            v-if="!idle"
            variant="link"
            class="btn"
            :disabled="busy"
            @click="$event.currentTarget.form.reportValidity() && save(false)"
            >{{ removing ? 'Remove without restarting' : 'Save for later' }}</UButton
          >
          <UButton
            variant="link"
            class="primary"
            type="submit"
            :disabled="busy || restartBlocked"
            :aria-describedby="restartBlocked ? 'restart-blocked' : undefined"
            >{{ busy ? 'Saving…' : (removing ? 'Remove' : 'Save') + (idle ? '' : ' and restart') }}</UButton
          >
        </div>
      </form>
    </template>
  </Modal>
</template>

<style scoped>
.variableEditor small {
  display: block;
  margin: 6px 0;
  color: var(--sub);
}
</style>
