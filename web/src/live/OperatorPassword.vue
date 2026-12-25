<script setup>
// Asked for only when the server requires it. The caller clears it once sent.
const password = defineModel({ type: String })
</script>
<template>
  <label>Operator password
    <UInput v-model="password" type="password" autocomplete="off" class="controlField" variant="none" required />
  </label>
</template>
