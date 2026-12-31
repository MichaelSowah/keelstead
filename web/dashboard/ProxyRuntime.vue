<script setup>
import {computed,ref,watch} from 'vue'
import {submitted} from './access.js'
import {utcTime} from './project.js'
import ProxyCheck from './ProxyCheck.vue'
import {followWarning,newAddress,proxyReady,upstreamHint} from './proxy.js'
import ProxyPassword from './ProxyPassword.vue'
import TaskDialog from './TaskDialog.vue'
const props=defineProps({model:Object,info:Object,blocked:Boolean})
const emit=defineEmits(['save','reset'])
const labels={upstream:'Upstream URL',address:'Pinned address',health:'Health path',use:'Use the new address',follow:'Follow DNS changes'}
const key=ref('')
const value=ref('')
const disabled=computed(()=>!props.model || props.blocked || props.model.busy || !!props.model.locked)
const changes=computed(()=>key.value==='use'?{address:props.info.next}:key.value==='follow'?{follow:true}:{[key.value]:value.value.trim()})
const result=computed(()=>key.value ? props.model?.check(changes.value) : undefined)
const ready=computed(()=>proxyReady(result.value) && (key.value!=='use' || result.value.address===props.info.next))
function open(field){
  emit('reset')
  value.value=props.info[field] || ''
  key.value=field
}
watch(()=>props.model?.done,done=>{if(done)key.value=''})
function save(event){
  if(ready.value)emit('save',{...changes.value,...submitted(event),approvedAddress:result.value.address})
}
</script>
<template>
  <h2>Runtime settings</h2>
  <div class="banner" v-if="info.next" role="status">
    <strong>{{newAddress(info)}}</strong>
    <p>{{info.address}} → {{info.next}}</p>
    <UButton class="btn" variant="link" :disabled="disabled" @click="open('use')">{{labels.use}}</UButton>
  </div>
  <dl>
    <div v-for="field in ['upstream','address','health']" :key="field">
      <dt>{{labels[field]}}</dt>
      <dd>{{info[field] || '—'}}
        <UButton class="link" variant="link" :disabled="disabled" @click="open(field)">Edit</UButton>
      </dd>
    </div>
  </dl>
  <USwitch class="rSwitch" :model-value="!!info.follow" :label="labels.follow" :disabled="disabled || !info.canFollow"
    @update:model-value="on=>on?open('follow'):emit('save',{follow:false})"/>
  <p v-if="info.changed" class="taskHint">{{info.previous}} → {{info.address}} · {{utcTime(info.changed)}}</p>
  <p v-if="info.problem" class="banner" role="status">{{info.problem}}</p>
  <p v-if="!model">Not connected yet</p>
  <p v-else-if="model.locked" role="status">{{model.locked}}</p>
  <p v-else-if="!key" role="status">{{model.error || model.done}}</p>
  <TaskDialog v-if="key" :title="labels[key]" :busy="model.busy" :error="model.error"
    :disabled="!ready" :submit="key==='use'?labels.use:'Save changes'" @close="key='';emit('reset')" @submit="save">
    <p v-if="key==='follow'">{{followWarning}}</p>
    <p v-else-if="key==='use'">{{info.address}} → {{info.next}}</p>
    <label v-else class="taskField">{{labels[key]}}
      <input class="taskInput" v-model="value" required spellcheck="false" autocapitalize="none"/>
      <small v-if="key==='upstream'">{{upstreamHint}}</small>
    </label>
    <ProxyCheck :result="result"/>
    <ProxyPassword/>
  </TaskDialog>
</template>
