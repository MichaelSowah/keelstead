<script setup>
import {nextTick,ref} from 'vue'
import {missingFolders,missingPath,folderInvalid} from './docker.js'
const props=defineProps({paths:Array,image:Object,disabled:Boolean,update:Boolean})
const emit=defineEmits(['change'])
const area=ref()
function add(path=''){
  emit('change',[...props.paths,path])
  if(!path) nextTick(()=>Array.from(area.value?.querySelectorAll('input') || []).at(-1)?.focus())
}
</script>
<template>
  <div ref="area" class="taskGap">
    <template v-if="!update">
      <div class="between wrap">
        <strong>Kept folders</strong>
        <UButton variant="link" class="link" :disabled="disabled" @click="add()">Add</UButton>
      </div>
      <div v-for="(path,i) in paths" :key="i" class="taskGap">
        <div class="row">
          <UInput class="controlField grow" variant="none" aria-label="Kept folders" :disabled="disabled" required placeholder="/data"
            :model-value="path" @update:model-value="emit('change',paths.map((value,j)=>i===j?$event:value))"/>
          <UButton class="link" variant="link" :disabled="disabled" @click="emit('change',paths.filter((_,j)=>j!==i))">Remove</UButton>
        </div>
        <small v-if="path && folderInvalid(path,paths)" class="red" role="alert">This folder belongs to the system. Choose another one.</small>
      </div>
    </template>
    <p v-for="path in missingFolders(paths,image)" :key="path" class="banner" role="status">
      {{missingPath(path)}}
      <UButton class="link" variant="link" :disabled="disabled || folderInvalid(path,paths)" @click="add(path)">Add</UButton>
    </p>
  </div>
</template>
