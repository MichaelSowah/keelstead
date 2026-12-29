<script setup>
import { ref } from 'vue'
defineProps(['folders', 'reason', 'connected'])
const emit = defineEmits(['select'])
const path = ref(null)
</script>
<template>
  <div>
    <UButton
      type="button"
      variant="link"
      class="btn"
      :disabled="!connected || !!reason || !folders?.length"
      @click="path = '.'"
      >Browse directory</UButton
    >
    <small v-if="!connected">Not connected yet</small><small v-else-if="reason">{{ reason }}</small>
    <div v-if="path !== null && folders?.length" class="taskReview">
      <label class="taskField"
        >Release folder<select v-model="path" class="taskInput">
          <option v-for="dir in folders" :key="dir">{{ dir }}</option>
        </select></label
      >
      <div class="row wrap">
        <UButton type="button" class="btn" variant="link" @click="path = null">Cancel</UButton
        ><UButton
          class="primary"
          type="button"
          variant="link"
          @click="
            () => {
              emit('select', path)
              path = null
            }
          "
          >Use this directory</UButton
        >
      </div>
    </div>
  </div>
</template>
