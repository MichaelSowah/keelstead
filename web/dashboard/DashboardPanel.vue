<script setup>
defineProps({ title: String, count: Number, collapsible: Boolean, initial: Boolean, showHeader: Boolean })
</script>
<template>
  <div v-if="!collapsible" class="card block">
    <div v-if="showHeader" class="serverPanelHead">
      <h2>{{ title }}</h2>
      <span v-if="count != null" class="count">{{ count }}</span>
      <slot name="action" />
    </div>
    <slot />
  </div>
  <div v-else class="card block site-panel">
    <UCollapsible :default-open="initial" :unmount-on-hide="false">
      <UButton class="panel-toggle" variant="link" color="neutral">
        <Icon name="chevron-right" :size="16" />
        {{ title }}
        <span v-if="count != null" class="count">{{ count }}</span>
      </UButton>
      <template #content><slot /></template>
    </UCollapsible>
    <div v-if="$slots.action" class="panel-action"><slot name="action" /></div>
  </div>
</template>
