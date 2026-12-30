<script setup>
import { vFocusFirst } from './focusFirst.js'
import { ref, watch } from 'vue'
import OperatorFields from './OperatorFields.vue'
import { submitted } from './access.js'
const props = defineProps({ model: Object, sample: Boolean })
defineEmits(['apply'])
const open = ref(false),
  submittedChange = ref(false)
watch(
  () => props.model?.changed,
  () => {
    open.value = false
    submittedChange.value = false
  }
)
function review() {
  submittedChange.value = false
  open.value = true
}
</script>
<template>
  <section
    v-if="!model || model.changed || model.loading || model.done || model.error || model.readError"
    class="card pad bottom"
  >
    <div class="taskRow">
      <strong>{{ model?.changed ? 'Cloudflare changed its networks.' : 'Cloudflare networks' }}</strong>
      <UButton
        v-if="!open && (model?.changed || !model?.done)"
        class="btn"
        variant="link"
        :disabled="!model?.changed || model.loading || !!model.readError"
        @click="review"
        >Review and use</UButton
      >
    </div>
    <p v-if="!model">Not connected yet</p>
    <p v-else-if="model.loading">Checking Cloudflare networks…</p>
    <p v-else-if="model.readError" class="red" role="alert">{{ model.readError }}</p>
    <form
      v-else-if="open && model.changed"
      v-focus-first
      @submit.prevent="
        (e) => {
          submittedChange = true
          $emit('apply', submitted(e))
        }
      "
    >
      <p>Added · {{ model.added.join(', ') || 'None' }}</p>
      <p>Removed · {{ model.removed.join(', ') || 'None' }}</p>
      <OperatorFields v-if="model.added.length" :sample="sample" />
      <div class="taskRow taskGap">
        <UButton class="primary" type="submit" variant="link" :loading="model.busy"
          >Use these networks</UButton
        ><UButton class="link" variant="link" :disabled="model.busy" @click="open = false">Cancel</UButton>
      </div>
    </form>
    <p v-if="open && submittedChange && model?.error" class="red" role="alert">{{ model.error }}</p>
    <p v-if="model?.done && !model.changed" role="status">{{ model.done }}</p>
  </section>
</template>
