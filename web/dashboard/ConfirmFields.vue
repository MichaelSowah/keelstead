<script setup>
import SecretField from './SecretField.vue'
defineProps({code:Boolean,password:{type:Boolean,default:true}})
</script>
<template>
  <SecretField v-if="password" name="password" label="Your password"/>
  <label v-if="code" class="taskField">Authentication code
    <input class="taskInput" name="code" required inputmode="numeric" pattern="[0-9 ]{6,7}" autocomplete="one-time-code"/>
  </label>
</template>
