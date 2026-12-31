<script setup>
import { modes } from './wordpress.js'
const mode = defineModel()
defineProps({ disabled:Boolean })
</script>
<template>
  <fieldset :disabled="disabled" class="modeList">
    <legend>Plugins and themes</legend>
    <label v-for="(text,key) in modes" :key="key">
      <input type="radio" name="wpMode" :value="key" v-model="mode"/>
      <span>{{key}}<small>{{text}}</small></span>
    </label>
  </fieldset>
</template>
<style scoped>
.modeList input {flex:0 0 16px; width:16px; height:16px; margin-top:3px}
.modeList label {display:flex; flex-direction:row; align-items:flex-start; gap:10px; margin-top:10px; cursor:pointer}
.modeList small {display:block; color:var(--sub);font-weight:400;line-height:1.5}
</style>
