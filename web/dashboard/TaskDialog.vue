<script setup>
import { ref } from 'vue'
import Modal from '@nuxt/ui/components/Modal.vue'
defineProps({
  title: String,
  busy: Boolean,
  error: String,
  submit: String,
  disabled: Boolean,
  done: String,
  danger: Boolean
})
defineEmits(['close', 'submit'])
const button = ref()
defineExpose({ focus: () => button.value?.$el.focus() })
</script>
<template>
  <Modal
    :open="true"
    :title="title"
    :dismissible="!busy"
    :transition="false"
    :ui="{ overlay: 'ksShade', content: 'ksModal' }"
    @update:open="(v) => !v && !busy && $emit('close')"
  >
    <template #content>
      <form
        class="dialog taskDialog"
        autocomplete="off"
        @submit.prevent="
          !busy && (done || !disabled) && (done || !submit ? $emit('close') : $emit('submit', $event))
        "
      >
        <div class="between">
          <h2>{{ title }}</h2>
          <UButton aria-label="Close" class="ic" variant="link" :disabled="busy" @click="$emit('close')"
            ><Icon name="x"
          /></UButton>
        </div>
        <div class="taskBody">
          <template v-if="done"><p role="status">{{ done }}</p><slot name="result"/></template>
          <slot v-else />
          <p v-if="error" class="red" role="alert">{{ error }}</p>
        </div>
        <div class="end">
          <UButton v-if="!done && submit" variant="link" class="btn" :disabled="busy" @click="$emit('close')"
            >Cancel</UButton
          >
          <UButton
            ref="button"
            type="submit"
            variant="link"
            :class="danger && !done ? 'btn red' : 'primary'"
            :disabled="busy || (!done && disabled)"
            :loading="busy"
            >{{ done || !submit ? 'Done' : submit }}</UButton
          >
        </div>
      </form>
    </template>
  </Modal>
</template>
<style scoped>
form.taskDialog {
  display: flex;
  flex-direction: column;
  gap: 16px;
  overflow: hidden;
  max-height: 88dvh;
}
.taskBody {
  overflow-y: auto;
  min-height: 0;
  padding: 3px 4px 8px;
  overflow-wrap: anywhere;
}
.taskDialog > .end {
  padding-top: 14px;
  border-top: 1px solid var(--line);
  margin: 0;
  flex-wrap: wrap;
}
</style>
