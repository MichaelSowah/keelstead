<script setup>
import CopyCommand from './CopyCommand.vue'
defineProps({ model: Object })
</script>
<template>
  <div v-if="model?.locked" class="banner" role="status">
    {{ model.locked }}
    <CopyCommand v-if="model.lockCommand" :command="model.lockCommand" />
  </div>
</template>
