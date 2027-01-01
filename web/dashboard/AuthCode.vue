<script setup>
import { computed, onMounted, ref, useTemplateRef, watch } from 'vue'
import { codeMessage, waitMessage, validCode } from './access.js'
import CopyCommand from './CopyCommand.vue'

const props = defineProps({ live: Boolean, busy: Boolean, retryAfter: Number, failure: String })
const emit = defineEmits(['submit', 'back'])
const code = ref([])
const error = ref('')
const lost = ref(false)
const pin = useTemplateRef('pin')
const problem = computed(() => error.value ||
  (props.retryAfter && props.failure !== 'code_used' ? waitMessage(props.retryAfter)
    : props.failure === 'login' ? 'The password or code is not correct. Enter a new code, or go back and check your password.'
      : codeMessage(props.failure, props.retryAfter)))

const first = () => pin.value?.inputsRef[0]?.$el.focus()
// Its own autofocus comes a moment later, and then takes a digit that was already typed.
onMounted(first)
watch(code, () => { error.value = '' })
function submit() {
  if (props.busy || props.retryAfter) return
  const text = code.value.join('')
  if (!validCode(text)) {
    error.value = 'Enter six digits.'
    return first()
  }
  code.value = []
  emit('submit', text)
  first()
}
// A code that was complete before a wait ended is sent when it ends.
watch(() => props.busy || !!props.retryAfter, (waiting) => {
  if (!waiting && validCode(code.value.join(''))) submit()
})
</script>

<template>
  <form autocomplete="off" aria-labelledby="auth-title" @submit.prevent="submit">
    <h1 id="auth-title">Enter your code</h1>
    <p id="auth-code-help" class="authContext">Type the six digits from your authenticator app.</p>
    <div role="group" aria-label="Authentication code" aria-describedby="auth-code-help auth-error">
      <UPinInput
        ref="pin" v-model="code" class="pin" type="number" otp :length="6"
        :highlight="!!problem" :color="problem ? 'error' : 'primary'"
        @complete="$nextTick(submit)"
      />
    </div>
    <small v-if="!live">Review code 123456 · Try 111111 for reuse or 000000 for a wait.</small>
    <p v-if="problem" id="auth-error" class="authError" role="alert">{{ problem }}</p>
    <UButton variant="link" color="neutral" class="primary" type="submit" :disabled="busy || !!retryAfter" :loading="busy">
      Sign in
      <Icon name="arrow-right" />
    </UButton>
    <div class="codeLinks">
      <UButton class="link" variant="link" @click="emit('back')">Back</UButton>
      <UButton class="link" variant="link" :aria-expanded="lost" @click="lost = !lost">Lost your phone?</UButton>
    </div>
    <div v-if="lost"><CopyCommand command="keelstead operator two-factor --remove" /><small>Run it as root on the server.</small></div>
  </form>
</template>
