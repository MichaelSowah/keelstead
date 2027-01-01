<script setup>
import {ref} from 'vue'
import {generatePassword} from './wordpress.js'
defineProps({label:{type:String,default:'Password'},name:{type:String,default:'newPassword'},min:Number,generate:Boolean,optional:Boolean})
const input=ref(), visible=ref(false), copied=ref(false)
function random(){
  input.value.value=generatePassword()
  copied.value=false
}
async function copy(){
  if(!input.value.value)return input.value.focus()
  try{await navigator.clipboard.writeText(input.value.value); copied.value=true}
  catch{input.value.select()}
}
</script>
<template>
  <div>
    <label class="taskField">{{label}}
      <input ref="input" data-secret class="taskInput" :name="name" :required="!optional" :minlength="min"
        :type="visible?'text':'password'" spellcheck="false" autocapitalize="none" autocomplete="new-password" @input="copied=false"/>
    </label>
    <div v-if="generate" class="row wrap taskGap">
      <UButton type="button" variant="link" class="btn smallbtn" @click="random">Generate</UButton>
      <UButton type="button" variant="link" class="link" @click="visible=!visible">{{visible?'Hide':'Show'}}</UButton>
      <UButton type="button" variant="link" class="link" @click="copy">{{copied && input?.value?'Copied':'Copy'}}</UButton>
    </div>
    <slot/>
  </div>
</template>
