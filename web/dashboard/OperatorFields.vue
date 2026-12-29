<script setup>
defineProps({ code: Boolean, password: { type: Boolean, default: true }, sample: Boolean })
</script>
<template>
  <label v-if="password" class="taskField"
    >Operator password
    <input class="taskInput" name="password" aria-label="Operator password" type="password" required autocomplete="current-password" />
    <small v-if="sample">Design review only. Use a test password.</small>
  </label>
  <label v-if="code" class="taskField"
    >Authentication code
    <input
      class="taskInput"
      name="code"
      inputmode="numeric"
      autocomplete="one-time-code"
      required
      pattern="[0-9 ]+"
      placeholder="000 000"
    />
  </label>
</template>
