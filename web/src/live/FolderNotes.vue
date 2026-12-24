<script setup>
// What a reviewed folder exposes or removes. Shown before the confirmation.
defineProps({ notes: { type: Array, required: true } })
</script>
<template>
  <div v-for="note in notes" :key="note.title" class="folderNote" role="note">
    <Icon name="triangle-alert" :size="18" />
    <div><strong>{{ note.title }}</strong><p>{{ note.text }}</p></div>
  </div>
</template>
