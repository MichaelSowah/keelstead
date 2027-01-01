<script setup>
import {ref} from 'vue'
import {zones} from './team.js'
const props=defineProps({settings:Object,model:Object,facts:Array})
const display=ref(props.model?props.settings['Display name']:props.settings.Hostname),region=ref(props.settings['Server region']),zone=ref(props.settings['Time zone'])
</script>
<template>
  <form class="adminForm pad" @submit.prevent="model.save('Server settings','Save',{display,region,zone})">
    <h2>Server settings</h2>
    <dl><div><dt>Hostname</dt><dd>{{settings.Hostname}}</dd></div>
      <div v-for="k in ['System','Address','Hardware']"><dt>{{k}}</dt><dd>{{facts.find(x=>x[0]===k)?.[1]||'—'}}</dd></div>
    </dl>
    <fieldset :disabled="!model||!!model.busy">
      <div class="pair">
        <label class="taskField">Display name<input class="taskInput" name="display" v-model.trim="display" required/></label>
        <label class="taskField">Region<input class="taskInput" name="region" v-model.trim="region"/></label>
        <label class="taskField">Time zone<select class="taskInput" v-model="zone" aria-label="Time zone"><option v-for="v in zones">{{v}}</option></select>
          <small>For new accounts. Each person can choose another.</small></label>
      </div>
      <UButton class="primary" variant="link" type="submit" :loading="!!model?.busy">Save</UButton>
    </fieldset>
    <small v-if="!model">Not connected yet</small>
    <p v-else-if="model.section==='Server settings'" role="status">{{model.error||model.done}}</p>
  </form>
</template>
