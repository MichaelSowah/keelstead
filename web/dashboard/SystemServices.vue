<script setup>
import {ref} from 'vue'
import {restartable} from './server.js'
import {takeFields} from './team.js'
import ConfirmFields from './ConfirmFields.vue'
const props=defineProps({model:Object,rows:Array,code:Boolean})
const name=ref('')
async function restart(e){
  if(await props.model.save('Services','Restart',{service:name.value,...takeFields(e.currentTarget)}))name.value=''
}
</script>
<template>
  <table class="adminList">
    <thead><tr><th v-for="h in ['Service','Version','Memory','State','Actions']">{{h}}</th></tr></thead>
    <tbody><tr v-for="r in model?.services||rows" :key="r.name">
      <td data-label="Service"><div>{{r.name}}<small>{{r.desc}}</small></div></td>
      <td data-label="Version">{{r.version}}</td><td data-label="Memory">{{r.on?r.mem:'—'}}</td>
      <td data-label="State"><span class="badge" :class="{neutral:!r.on}">{{r.state||(r.on?'Running':'Stopped')}}</span></td>
      <td class="actions"><div class="row wrap">
        <UButton class="link" variant="link" :disabled="!model||!restartable(r.name)||!!model.busy" :title="!restartable(r.name)?'Only in the terminal.':undefined" @click="model.reset();name=r.name">Restart</UButton>
        <UButton class="link" variant="link" disabled>{{r.on?'Stop':'Start'}}</UButton>
      </div><small>Only in the terminal.</small><small v-if="!model&&restartable(r.name)">Not connected yet</small></td>
    </tr></tbody>
  </table>
  <form v-if="name" class="adminForm pad" @submit.prevent="restart">
    <h3>Restart · {{name}}</h3>
    <p>Running jobs finish first. The dashboard is away for a moment.</p>
    <p v-if="model.running">{{model.running}}</p>
    <ConfirmFields :password="false" :code="code"/>
    <p v-if="model.error" class="red" role="alert">{{model.error}}</p>
    <div class="row wrap">
      <UButton variant="link" class="btn" type="button" @click="name=''">Cancel</UButton>
      <UButton variant="link" class="primary" type="submit" :loading="!!model.busy">Restart</UButton>
    </div>
  </form>
  <p class="pad" v-else-if="model?.section==='Services'" role="status">{{model.done}}</p>
</template>
