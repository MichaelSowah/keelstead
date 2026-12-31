<script setup>
import {nextTick,ref} from 'vue'
import {missingFolders,missingPath,folderProblem,folderLimit,cleanPath} from './docker.js'
const props=defineProps({paths:Array,image:Object,disabled:Boolean,update:Boolean})
const emit=defineEmits(['change'])
const area=ref()
function updatePath(i,value) {
  if(props.paths[i]!==value)emit('change',props.paths.map((path,j)=>i===j?value:path))
}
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
        <UButton variant="link" class="link" :disabled="disabled || paths.length>=folderLimit" @click="add()">Add</UButton>
      </div>
      <div v-for="(path,i) in paths" :key="i" class="taskGap">
        <div class="row">
          <UInput class="controlField grow" variant="none" aria-label="Kept folders" :disabled="disabled" required placeholder="/data"
            :model-value="path" @update:model-value="updatePath(i,$event)" @blur="updatePath(i,cleanPath(path))"/>
          <UButton class="link" variant="link" :disabled="disabled" @click="emit('change',paths.filter((_,j)=>j!==i))">Remove</UButton>
        </div>
        <small v-if="folderProblem(path,paths)" class="red" role="alert">{{folderProblem(path,paths)}}</small>
      </div>
    </template>
    <p v-for="path in missingFolders(paths,image)" :key="path" class="banner" role="status">
      {{folderProblem(path,[...paths,path]) || missingPath(path)}}
      <UButton class="link" variant="link" :disabled="disabled || !!folderProblem(path,[...paths,path])" @click="add(path)">Add</UButton>
    </p>
  </div>
</template>
