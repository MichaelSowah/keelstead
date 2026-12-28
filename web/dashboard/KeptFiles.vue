<script setup>
defineProps({ lines: Array })
</script>
<template>
  <details v-for="line in lines" :key="line.text" class="keptFiles">
    <summary>{{ line.text }}</summary>
    <ul>
      <li v-for="(file, i) in line.files" :key="i"><code>{{ file.path }}</code> {{ file.text }}</li>
    </ul>
    <p v-if="line.more">{{ line.more }}</p>
  </details>
</template>
<style scoped>
.keptFiles { margin-top: 6px; font-size: 13px; }
.keptFiles summary { cursor: pointer; }
.keptFiles ul { margin: 6px 0; padding-left: 18px; list-style: disc; }
.keptFiles li, .keptFiles p { color: var(--sub); overflow-wrap: anywhere; white-space: normal; }
</style>
