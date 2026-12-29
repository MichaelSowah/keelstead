<script setup>
import { onUnmounted } from 'vue'
const props = defineProps(['file'])
const url = URL.createObjectURL(props.file.blob)
onUnmounted(() => URL.revokeObjectURL(url))
</script>
<template><img :src="url" :alt="file.name" class="art" /></template>
