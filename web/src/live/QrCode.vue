<script setup>
// Drawn in this page: the address never leaves it, not even as an image.
import { computed } from 'vue'
import { qrPath } from '../qr'
const props = defineProps({ text: String })
const code = computed(() => props.text ? qrPath(props.text) : null)
</script>
<template>
  <svg v-if="code" class="qrCode" role="img" aria-label="Authenticator QR code" :viewBox="'0 0 ' + code.size + ' ' + code.size" shape-rendering="crispEdges">
    <rect width="100%" height="100%" fill="#fff" /><path :d="code.path" fill="#000" />
  </svg>
</template>
<style scoped>
.qrCode { width: 100%; height: 100%; display: block; border-radius: 9px; }
</style>
