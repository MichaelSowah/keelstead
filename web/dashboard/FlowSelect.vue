<script setup>
defineProps({ items: Array, label: String })
const value = defineModel()
</script>
<template>
  <label
    >{{ label }}
    <USelect v-model="value" :items="items" class="ksSelect" :aria-label="label" :ui="{ content: 'ksChoices' }">
      <template #trailing><Icon name="chevron-down" :size="15" /></template>
    </USelect>
  </label>
</template>
