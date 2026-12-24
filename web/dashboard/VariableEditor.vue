<script setup>
import { computed, ref, nextTick } from 'vue'
import Modal from '@nuxt/ui/components/Modal.vue'
import { useDashboard } from './context.js'
import FlowSelect from './FlowSelect.vue'
import ReviewPassword from './ReviewPassword.vue'
import { keyError, valueError } from './siteDraft.js'

const { s } = useDashboard()
const flow = s.flow
const { site, item, removing } = flow.variable
const restartBlocked = computed(() => !site.stopped && flow.deploying(site))
const name = ref(item?.Name || '')
const appKey = computed(() => site.settings['Build preset'] === 'Laravel' && name.value.trim() === 'APP_KEY')
const type = ref(item?.Type || 'Secret')
const value = ref(item?.Type === 'Setting' ? item.Value : '')
const error = ref('')
const title = computed(() =>
  removing ? 'Remove ' + item.Name + '?' : item ? 'Edit variable' : 'Add variable'
)
function close() {
  flow.variable = null
}
function save(restart) {
  if (restart && restartBlocked.value) return
  const key = name.value.trim()
  if (!removing) {
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) {
      error.value = 'Use letters, numbers and underscores. Start with a letter or underscore.'
      return
    }
    if (site.vars.some((v) => v !== item && v.Name === key)) {
      error.value = 'This variable already exists.'
      return
    }
    if (!value.value) {
      error.value = 'Enter a sample value.'
      return
    }
    error.value = valueError(key, value.value) || (appKey.value ? keyError(value.value) : '')
    if (error.value) return
    const kind = appKey.value ? 'Secret' : type.value
    const variable = { Name: key, Type: kind, Value: kind === 'Secret' ? '••••••••' : value.value }
    if (item) Object.assign(item, variable)
    else site.vars.push(variable)
  } else site.vars.splice(site.vars.indexOf(item), 1)
  close()
  site.variableRevision = (site.variableRevision || 0) + 1
  site.restartRequired = true
  flow.job((removing ? 'Removed ' : 'Saved ') + key, site.name)
  if (restart) flow.restart(site)
  else
    site.environmentMessage =
      key +
      (removing ? ' removed.' : ' saved.') +
      (site.stopped
        ? ' Changes apply when you start the site.'
        : ' The running site still uses the previous settings.')
  flow.result(site, '', 'Settings')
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
      <form class="dialog variableEditor" autocomplete="off" @submit.prevent="save(!site.stopped)">
        <div class="between">
          <h2>{{ title }}</h2>
          <UButton variant="link" class="ic" aria-label="Close" @click="close"><Icon name="x" /></UButton>
        </div>
        <template v-if="!removing">
          <label
            >Name<UInput v-model="name" class="controlField" variant="none" placeholder="MAIL_PASSWORD"
          /></label>
          <FlowSelect v-if="!appKey" v-model="type" :items="['Secret', 'Setting']" label="Type" />
          <label
            >Value<UInput
              class="controlField"
              v-model="value"
              variant="none"
              :type="appKey || type === 'Secret' ? 'password' : 'text'"
              autocomplete="new-password"
              placeholder="Sample value only"
          /></label>
          <p v-if="error" role="alert" class="red">{{ error }}</p>
        </template>
        <p v-if="appKey || (site.settings['Build preset'] === 'Laravel' && item?.Name === 'APP_KEY')">
          Changing the encryption key can prevent Laravel from reading previously encrypted data.
        </p>
        <ReviewPassword />
        <p v-if="restartBlocked" id="restart-blocked" role="status">
          A deployment is running for {{ site.name }}. You can save changes now and restart after it finishes.
        </p>
        <p v-else>
          {{
            site.stopped
              ? 'Changes take effect the next time you start this site.'
              : 'Restart ' + site.name + ' to apply all saved changes, or save now and restart later.'
          }}
        </p>
        <div class="end wrap">
          <UButton
            v-if="!site.stopped"
            variant="link"
            class="btn"
            @click="$event.currentTarget.form.reportValidity() && save(false)"
            >{{ removing ? 'Remove without restarting' : 'Save for later' }}</UButton
          >
          <UButton
            variant="link"
            class="primary"
            type="submit"
            :disabled="restartBlocked"
            :aria-describedby="restartBlocked ? 'restart-blocked' : undefined"
            >{{ removing ? 'Remove' : 'Save' }}{{ site.stopped ? '' : ' and restart' }}</UButton
          >
        </div>
      </form>
    </template>
  </Modal>
</template>
