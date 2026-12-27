<script setup>
import { ref } from 'vue'
import {codeMessage,waitMessage,validCode,digits} from './access.js'
import CopyCommand from './CopyCommand.vue'
const lost=ref(false)
import KeelsteadLogo from './KeelsteadLogo.vue'

const props = defineProps({
  register: Boolean,
  expired: Boolean,
  canCreateAdmin: Boolean,
  host: String,
  email: String,
  // The installed console: the password goes to the sign-in request. Email stays
  // as approved; the API checks only the password until accounts arrive.
  live: Boolean,
  failure: String,
  busy:Boolean, twoFactor:Boolean, retryAfter:Number
})
const emit = defineEmits(['submit', 'switch'])
const visible = ref(false)
const error = ref('')

function submit(event) {
  const fields = event.currentTarget.elements
  const name = props.register ? fields.fullName.value.trim() : ''
  if (props.register && !name) {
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
  const code=fields.code && digits(fields.code.value)
  if(fields.code && !validCode(code)){error.value='Enter six digits.';fields.code.focus();return}
  if(fields.code) fields.code.value=''
  if (!props.live) {
    fields.password.value=''
    if(fields.confirmation) fields.confirmation.value=''
    return emit('submit', { name, email: fields.email.value.trim(),code })
  }
  const password = fields.password.value
  fields.password.value = ''
  emit('submit', { name, email: fields.email.value.trim(), password,...(code && {code}) })
}
</script>

<template>
  <main class="login">
    <div class="authPanel">
      <div class="brand"><KeelsteadLogo /></div>
      <div class="card">
        <form autocomplete="off" aria-labelledby="auth-title" @submit.prevent="submit" @input="error = ''">
          <h1 id="auth-title">{{ register ? 'Create account' : 'Sign in' }}</h1>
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
              pattern="123456"
              required
              placeholder="123456"
            />
            <small>Use 123456 for this review.</small>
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
            :required="!live"
            :defaultValue="register || live ? '' : email"
            placeholder="alex@example.com"
            autocapitalize="none"
            spellcheck="false"
          />
          <label for="auth-password">Password</label>
          <div class="authPassword">
            <UInput
              variant="none"
              class="controlField"
              id="auth-password"
              name="password"
              :type="visible ? 'text' : 'password'"
              required
              :minlength="register ? 8 : 1"
              :defaultValue="register || live ? '' : 'fictional'"
              :placeholder="register ? 'At least 8 characters' : 'Enter your password'"
              :autocomplete="live ? 'current-password' : 'new-password'"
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
          <template v-if="twoFactor && !register">
            <label for="auth-code">Authentication code</label>
            <input class="taskInput" id="auth-code" name="code" inputmode="numeric" autocomplete="one-time-code" placeholder="000 000" required/>
            <small v-if="!live">Review code 123456 · Try 111111 for reuse or 000000 for a wait.</small>
            <UButton class="link" variant="link" :aria-expanded="lost" @click="lost=!lost">Lost your phone?</UButton>
            <div v-if="lost"><CopyCommand command="keelstead operator two-factor --remove"/><small>Run it as root on the server.</small></div>
          </template>
          <template v-if="register">
            <label for="auth-confirm">Confirm password</label>
            <UInput
              variant="none"
              class="controlField"
              id="auth-confirm"
              name="confirmation"
              type="password"
              required
              autocomplete="new-password"
              placeholder="Repeat your password"
              :aria-invalid="!!error && error.startsWith('Passwords')"
              aria-describedby="auth-error"
            />
          </template>
          <p v-if="error || retryAfter || failure" id="auth-error" class="authError" role="alert">{{ error || (retryAfter && failure!=='code_used' ? waitMessage(retryAfter) : codeMessage(failure,retryAfter)) }}</p>
          <UButton variant="link" color="neutral" class="primary" type="submit" :disabled="busy || !!retryAfter" :loading="busy">
            {{ register ? 'Create account' : 'Sign in' }}
            <Icon name="arrow-right" />
          </UButton>
        </form>
        <div v-if="canCreateAdmin" class="authSwitch">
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
