<script setup>
import { nextTick, ref, watch } from 'vue'
import { codeMessage, waitMessage } from './access.js'
import AuthCode from './AuthCode.vue'
import KeelsteadLogo from './KeelsteadLogo.vue'

const props = defineProps({
  register: Boolean,
  expired: Boolean, legacy: Boolean, complete: Boolean,
  canCreateAdmin: Boolean,
  host: String,
  email: String,
  live: Boolean,
  failure: String,
  busy: Boolean, retryAfter: Number,
  // The password is given. Now the code.
  codeStep: Boolean
})
const emit = defineEmits(['submit', 'back', 'switch'])
const visible = ref(false)
const error = ref('')
// Back from the code.
watch(() => props.codeStep, async (on) => {
  if (on) return
  await nextTick()
  document.getElementById('auth-password')?.focus()
})

function submit(event) {
  const fields = event.currentTarget.elements
  const name = props.register || props.complete ? fields.fullName.value.trim() : ''
  if ((props.register || props.complete) && !name) {
    error.value = 'Enter your name.'
    fields.fullName.focus()
    return
  }
  if (props.register && fields.password.value !== fields.confirmation.value) {
    error.value = 'Passwords do not match.'
    fields.confirmation.focus()
    return
  }
  if(props.retryAfter || props.busy)return
  const data = { name, email: fields.email.value.trim() }
  if (props.register) {
    data.setupCode = fields.setupCode.value.replaceAll('-', '').toUpperCase()
    fields.setupCode.value = fields.confirmation.value = ''
  }
  if (!props.complete) {
    data.password = fields.password.value
    fields.password.value = ''
    visible.value = false
  }
  emit('submit', data)
}
</script>

<template>
  <main class="login">
    <div class="authPanel">
      <div class="brand"><KeelsteadLogo /></div>
      <div class="card">
        <AuthCode
          v-if="codeStep && !register"
          :live="live" :busy="busy" :retry-after="retryAfter" :failure="failure"
          @submit="emit('submit', { code: $event })"
          @back="emit('back')"
        />
        <form v-else autocomplete="off" aria-labelledby="auth-title" @submit.prevent="submit" @input="error = ''">
          <h1 id="auth-title">{{ complete ? 'Complete your account' : register ? 'Create account' : 'Sign in' }}</h1>
          <p class="authContext">{{ register ? 'Main administrator setup' : 'Operator access' }}<template v-if="!live"> · {{ host }}</template></p>
          <p v-if="expired && !register" role="alert" class="banner">
            Your session expired. Sign in again to return to your last page.
          </p>
          <template v-if="register">
            <label for="setup-code">One-time setup code</label>
            <UInput
              class="controlField"
              variant="none"
              id="setup-code"
              name="setupCode"
              autocomplete="off"
              pattern="[A-Za-z0-9]{4}-?[A-Za-z0-9]{4}-?[A-Za-z0-9]{4}"
              required
              placeholder="ABCD-EFGH-JKLM"
            />
            <small>Printed in the terminal by keelstead api enable. Valid for 30 minutes.</small>
          </template>
          <template v-if="register || complete">
            <label for="auth-name">Full name</label>
            <UInput
              variant="none"
              class="controlField"
              id="auth-name"
              name="fullName"
              required
              maxlength="80"
              placeholder="Alex Morgan"
            />
          </template>
          <label for="auth-email">Email address</label>
          <UInput
            variant="none"
            class="controlField"
            id="auth-email"
            type="email"
            name="email"
            :required="register || complete || !legacy"
            :defaultValue="register || live || complete ? '' : email"
            placeholder="alex@example.com"
            autocapitalize="none"
            spellcheck="false"
          />
          <template v-if="!complete">
          <label for="auth-password">Password</label>
          <div class="authPassword">
            <UInput
              variant="none"
              class="controlField"
              id="auth-password"
              name="password"
              :type="visible ? 'text' : 'password'"
              required
              :minlength="register ? 15 : 1"
              :placeholder="register ? 'At least 15 characters' : 'Enter your password'"
              :autocomplete="live && !register ? 'current-password' : 'new-password'"
              spellcheck="false"
              autocapitalize="none"
            />
            <UButton
              variant="link"
              color="neutral"
              type="button"
              :aria-label="visible ? 'Hide password' : 'Show password'"
              @click="visible = !visible"
            >
              <Icon :name="visible ? 'eye-off' : 'eye'" :size="17" />
            </UButton>
          </div>
          <template v-if="register">
            <label for="auth-confirm">Confirm password</label>
            <UInput
              variant="none"
              class="controlField"
              id="auth-confirm"
              name="confirmation" minlength="15"
              type="password"
              required
              autocomplete="new-password"
              placeholder="Repeat your password"
              :aria-invalid="!!error && error.startsWith('Passwords')"
              aria-describedby="auth-error"
            />
          </template>
          </template>
          <p v-if="error || retryAfter || failure" id="auth-error" class="authError" role="alert">{{ error || (retryAfter && failure!=='code_used' ? waitMessage(retryAfter) : codeMessage(failure,retryAfter)) }}</p>
          <UButton variant="link" color="neutral" class="primary" type="submit" :disabled="busy || !!retryAfter" :loading="busy">
            {{ complete ? 'Save' : register ? 'Create account' : 'Sign in' }}
            <Icon name="arrow-right" />
          </UButton>
        </form>
        <div v-if="canCreateAdmin && !codeStep && !complete && !live" class="authSwitch">
          {{ register ? 'Already have an account?' : 'First-time setup?' }}
          <UButton variant="link" class="link" @click="emit('switch')">
            {{ register ? 'Sign in' : 'Create account' }}
          </UButton>
        </div>
      </div>
      <p v-if="!live" class="authHint">
        <Icon name="info" :size="14" />
        Preview only. Use sample details.
      </p>
    </div>
  </main>
</template>
