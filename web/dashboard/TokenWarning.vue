<script setup>
defineProps({ image: Boolean })
defineEmits(['enable'])
</script>
<template>
  <div class="banner taskGap">
    <p>
      Two-factor login is off. Anyone who gets your panel password can use this token
      {{
        image
          ? 'to download your private images. Give it read access to only the images you need.'
          : 'to read your private code. Give it read access to only the repositories you need.'
      }}
    </p>
    <UButton variant="link" class="link" @click="$emit('enable')">Turn on two-factor login</UButton>
  </div>
</template>
