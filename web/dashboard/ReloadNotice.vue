<script setup>
defineProps({ twice: Boolean })
</script>
<template>
  <p class="banner taskGap">
    <Icon name="triangle-alert" :size="16" /> Caddy reloads {{ twice ? 'twice ' : '' }}for all sites. Open WebSocket connections close,
    and a visitor connecting at that moment may have to try again.
  </p>
</template>
