<script setup>
const acknowledged = defineModel({ type: Boolean })
</script>
<template>
  <p class="caution">Anyone on the internet will be able to reach this service. Check its authentication before publishing.</p>
  <UCheckbox class="choice" v-model="acknowledged" label="I intend to publish this local service on the public internet" />
</template>
