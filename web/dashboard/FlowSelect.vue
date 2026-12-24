<script setup>
defineProps({ items: Array, label: String, disabled: Boolean, placeholder: String })
const value = defineModel()
</script>
<template>
  <label
    >{{ label }}
    <USelect v-model="value" :items="items" :disabled="disabled" :placeholder="placeholder" class="ksSelect" :aria-label="label" :ui="{ content: 'ksChoices' }">
      <template #trailing><Icon name="chevron-down" :size="15" /></template>
    </USelect>
  </label>
</template>
