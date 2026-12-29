<script setup>
import { ref } from 'vue'
import OperatorFields from './OperatorFields.vue'
import { submitted } from './access.js'
defineProps({ model: Object, sample: Boolean })
defineEmits(['apply'])
const open = ref(false)
</script>
<template>
  <section
    v-if="!model || model.changed || model.loading || model.done || model.error"
    class="card pad bottom"
  >
    <div class="taskRow">
      <strong>{{ model?.changed ? 'Cloudflare changed its networks.' : 'Cloudflare networks' }}</strong>
      <UButton
        v-if="!open && !model?.done"
        class="btn"
        variant="link"
        :disabled="!model?.changed || model.loading"
        @click="open = true"
        >Review and use</UButton
      >
    </div>
    <p v-if="!model">Not connected yet</p>
    <p v-else-if="model.loading">Checking Cloudflare networks…</p>
    <form v-else-if="open && model.changed" @submit.prevent="$emit('apply', submitted($event))">
      <p>Added · {{ model.added.join(', ') || 'None' }}</p>
      <p>Removed · {{ model.removed.join(', ') || 'None' }}</p>
      <OperatorFields v-if="model.added.length" :sample="sample" />
      <div class="taskRow taskGap">
        <UButton class="primary" type="submit" variant="link" :loading="model.busy"
          >Use these networks</UButton
        ><UButton class="link" variant="link" :disabled="model.busy" @click="open = false">Cancel</UButton>
      </div>
    </form>
    <p v-if="model?.error" class="red" role="alert">{{ model.error }}</p>
    <p v-if="model?.done" role="status">{{ model.done }}</p>
  </section>
</template>
