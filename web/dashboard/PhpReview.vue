<script setup>
defineProps({ facts: { type: Object, required: true } })
</script>
<template>
  <dl v-if="facts.changes.length">
    <div v-for="[label, change] in facts.changes" :key="label">
      <dt>{{ label }}</dt>
      <dd>{{ change }}</dd>
    </div>
  </dl>
  <p :class="facts.memory.over ? 'banner' : 'taskHint'">
    <strong>PHP memory{{ facts.memory.over ? ' could exceed the site limit' : '' }}.</strong>
    {{ facts.memory.text }}
  </p>
</template>
