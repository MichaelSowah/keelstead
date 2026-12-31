<script setup>
import { changeText } from './wordpress.js'
defineProps({ changes:Array, busy:Boolean })
defineEmits(['activate','remove'])
</script>
<template>
  <div v-for="(change,i) in changes" :key="[change.group,change.action,change.item.name].join(':')" class="taskRow taskGap">
    <strong>{{changeText(change)}}</strong>
    <UCheckbox v-if="change.action==='Add' && change.group==='Plugins'" label="Activate it"
      :disabled="busy" :model-value="!!change.activate" @update:model-value="$emit('activate',i,$event)"/>
    <UButton class="link" variant="link" :disabled="busy" :aria-label="'Remove '+change.item.name" @click="$emit('remove',i)">Remove</UButton>
  </div>
  <div class="taskGap">
    <UCheckbox label="Back up the site before updating" :model-value="true" disabled/>
    <small>Plugins can change the database at their first start.</small>
  </div>
</template>
