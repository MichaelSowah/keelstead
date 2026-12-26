<script setup>
defineProps({ value: Number, max: Number, label: String })
</script>

<template>
  <div
    class="transferTrack"
    role="progressbar"
    :aria-label="label"
    :aria-valuemin="0"
    :aria-valuenow="value"
    :aria-valuemax="max"
  >
    <div :style="{ width: (value / max) * 100 + '%' }"></div>
  </div>
</template>

<style scoped>
.transferTrack {
  height: 6px;
  overflow: hidden;
  border-radius: 6px;
  margin-top: 12px;
  background: var(--line);
}
.transferTrack > div {
  background: var(--blue);
  height: 100%;
  border-radius: inherit;
}
@media (prefers-reduced-motion: no-preference) {
  .transferTrack > div {
    transition: width 180ms ease;
  }
}
</style>
