<template>
  <!-- Keep sample credentials out of the form model, job and history. -->
  <label class="reviewPassword">
    Operator password
    <UInput
      type="password"
      autocomplete="new-password"
      class="controlField ksInput"
      variant="none"
      aria-label="Operator password"
      placeholder="Use a test password"
      required
    />
    <small>Design review only. Never enter your real password.</small>
  </label>
</template>
<style scoped>
.reviewPassword small {
  display: block;
  font-size: 12.5px;
  font-weight: 430;
  margin-top: 7px;
  color: var(--sub);
}
</style>
