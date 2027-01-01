<script setup>
import {countdown} from './server.js'
defineProps({model:Object})
</script>
<template>
  <aside v-if="model?.pending" role="alert" class="firewallBar card pad row wrap">
    <div><strong>New rules are active. Keep them?</strong><p>Without an answer they are undone in {{countdown(model.seconds)}}.</p></div>
    <UButton class="primary" variant="link" @click="model.settle(true)">Keep</UButton>
    <UButton class="btn" variant="link" @click="model.settle(false)">Undo now</UButton>
  </aside>
</template>
<style scoped>
.firewallBar{position:fixed;bottom:24px;left:50%;transform:translateX(-50%);width:min(630px,94vw);z-index:110;gap:12px;box-shadow:0 5px 28px #0003;border:2px solid var(--blue)}
.firewallBar div{flex:1 1 320px}
</style>
