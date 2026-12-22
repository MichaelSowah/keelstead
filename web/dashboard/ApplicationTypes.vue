<script setup>
import { types, typeIndex } from './data.js'

defineProps({ live: Boolean, selected: Number })
defineEmits(['choose'])
const supported = new Set(Object.values(typeIndex))
</script>

<template>
  <div class="types" role="group" aria-label="Application type">
    <UButton
      v-for="([name, icon, description], i) in types"
      :key="name"
      variant="link"
      color="neutral"
      type="button"
      :class="{ selected: selected === i }"
      :aria-pressed="selected === i"
      :disabled="live && !supported.has(i)"
      @click="$emit('choose', i)"
    >
      <span class="mark" :class="'mark' + i"><Icon :name="icon" :size="21" /></span>
      <span class="grow">
        <strong>{{ name }}</strong>
        <small>{{ description }}</small>
        <small v-if="live && !supported.has(i)">Not connected yet</small>
      </span>
      <Icon v-if="selected === i" name="circle-check" />
    </UButton>
  </div>
</template>
