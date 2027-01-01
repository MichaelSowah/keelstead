<script setup>
defineProps({ denied:Boolean, title: String, count: Number, collapsible: Boolean, initial: Boolean, showHeader: Boolean })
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
      <template #content>
        <template v-if="denied">
          <p class="pad">Your role cannot do this.</p>
          <fieldset disabled style="display:contents"><slot /></fieldset>
        </template>
        <slot v-else/>
      </template>
    </UCollapsible>
    <div v-if="$slots.action" class="panel-action"><fieldset v-if="denied" disabled title="Your role cannot do this." style="display:contents"><slot name="action" /></fieldset><slot v-else name="action" /></div>
  </div>
</template>
