<script setup>
import { onMounted, ref } from 'vue'
// Drawn, because the security policy of the dashboard shows only pictures of its own server.
const props = defineProps(['file']), canvas = ref(null), failed = ref(false)
onMounted(async () => {
  try {
    const all = await createImageBitmap(props.file.blob), to = canvas.value
    if (to) {
      const scale = Math.min(1, 1600 / Math.max(all.width, all.height))
      to.width = Math.max(1, Math.round(all.width * scale)); to.height = Math.max(1, Math.round(all.height * scale))
      to.getContext('2d').drawImage(all, 0, 0, to.width, to.height)
    }
    all.close()
  } catch { failed.value = true }
})
</script>
<template>
  <p v-if="failed">{{ file.name }}</p>
  <canvas v-else ref="canvas" role="img" :aria-label="file.name" class="art"></canvas>
</template>
