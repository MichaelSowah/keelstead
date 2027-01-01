<script setup>
import { onMounted, ref, watch } from 'vue'
import KeelsteadLogo from './KeelsteadLogo.vue'
import ConfirmFields from './ConfirmFields.vue'
import { takeFields } from './team.js'

const props = defineProps({ model: Object, code: Boolean })
defineEmits(['skip', 'continue'])
const title = ref()
const steps = ['Domain points here', 'Certificate', 'Address answers']
onMounted(() => title.value.focus())
watch(() => props.model.on, () => title.value.focus(), { flush: 'post' })

function turnOn(event) {
  if (props.model.busy || props.model.on) return
  const fields = takeFields(event.currentTarget)
  fields.domain = fields.domain.trim()
  props.model.save('Turn on', fields)
}
</script>

<template>
  <main class="login">
    <div class="authPanel">
      <div class="brand"><KeelsteadLogo /></div>
      <div class="card">
        <form class="adminForm" aria-labelledby="domain-title" @submit.prevent="turnOn">
          <h1 id="domain-title" ref="title" tabindex="-1">{{ model.on ? 'Your panel domain is on' : 'Set a panel domain' }}</h1>
          <template v-if="model.on">
            <a class="link" :href="'https://' + model.domain" target="_blank" rel="noopener noreferrer">https://{{ model.domain }}</a>
            <p>You sign in there once more. The tunnel still works.</p>
            <UButton type="button" class="primary" variant="link" @click="$emit('continue')">Continue</UButton>
          </template>
          <template v-else>
            <p>Open this dashboard at your own address instead of through the tunnel. Point the domain to this server first.</p>
            <fieldset :disabled="!!model.busy">
              <label class="taskField">Panel domain
                <input class="taskInput" name="domain" placeholder="panel.example.com" required autocapitalize="none" spellcheck="false" />
              </label>
              <ConfirmFields :code="code" />
            </fieldset>
            <small>The sign-in page is then open to everybody. Basic authentication, allowed networks and two-factor login are there if you want them.</small>
            <p v-if="model.step" role="status">
              <template v-for="(step, i) in steps" :key="step">
                <span v-if="i"> · </span><span :class="{ selected: model.step === step, red: model.step === step && model.error }">{{ step }}</span>
              </template>
            </p>
            <p v-if="model.error" role="alert" class="red">{{ model.error }}</p>
            <div class="row">
              <UButton type="submit" variant="link" class="primary" :loading="!!model.busy">Turn on</UButton>
              <UButton type="button" variant="link" class="btn" @click="$emit('skip')">Skip</UButton>
            </div>
          </template>
        </form>
      </div>
    </div>
  </main>
</template>

<style scoped>
.authPanel .adminForm .primary { margin-top: 0; }
.authPanel .row .primary { flex: 1; width: auto; }
.authPanel .adminForm .taskField, .authPanel p { margin: 0; }
.authPanel h1:focus { outline-offset: 4px; }
</style>
