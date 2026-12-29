<script setup>
import { useDashboard } from './context.js'
import light from './brand/Keelstead-horizontal-light.svg'
import dark from './brand/Keelstead-horizontal-dark.svg'
import blue from './brand/Keelstead-symbol-blue.svg'
import white from './brand/Keelstead-symbol-white.svg'

defineProps({ header: Boolean })
const { s } = useDashboard()
</script>

<template>
  <picture>
    <source v-if="header" media="(max-width: 740px)" :srcset="s.mode ? white : blue" />
    <img :src="s.mode ? dark : light" alt="Keelstead" />
  </picture>
</template>

<style scoped>
picture {
  display: block;
  width: 190px;
  max-width: 100%;
  aspect-ratio: 610 / 136;
}
img {
  display: block;
  width: 100%;
  height: 100%;
}
.topbar picture {
  width: 144px;
}
@media (max-width: 740px) {
  .topbar picture {
    width: 28px;
    aspect-ratio: 1;
  }
}
</style>
