<script setup>
import {ref,computed} from 'vue'
import SecretField from './SecretField.vue'
import {draftField,zones,localTime,takeFields} from './team.js'
const props=defineProps({model:Object,access:Object})
const emit=defineEmits(['twoFactor','save'])
const me=computed(()=>props.model?.me)
const name=draftField(()=>me.value?.Name||'')
const timeZone=draftField(()=>me.value?.Zone)
const email=draftField(()=>me.value?.Email||'')
const mismatch=ref(false)
function save(action,event){
  const form=event.currentTarget
  if(action==='Password' && form.elements.newPassword.value!==form.elements.confirmation.value){
    mismatch.value=true
    return form.elements.confirmation.focus()
  }
  const fields=takeFields(form)
  delete fields.confirmation
  emit('save',action,fields)
}
</script>
<template>
  <div class="stack">
    <h1>Account settings</h1>
    <p v-if="!model">Not connected yet</p>
    <p v-else-if="model.loading || !model.readError && !me" role="status">Loading…</p>
    <p v-else-if="model.readError" role="alert">{{model.readError}}</p>
    <template v-else>
      <form class="card pad adminForm" @submit.prevent="save('Profile',$event)">
        <h2>Profile</h2>
        <fieldset :disabled="!model || !!model.busy">
          <div class="pair">
            <label class="taskField">Full name<input class="taskInput" name="Name" v-model.trim="name" required pattern=".*\S.*"/></label>
            <label class="taskField">Email address<input class="taskInput" type="email" name="Email" v-model.trim="email" required/></label>
            <label class="taskField">Time zone<select class="taskInput" name="Zone" v-model="timeZone"><option v-for="z in zones" :key="z">{{z}}</option></select></label>
          </div>
          <SecretField v-if="model && email!==me.Email" name="password" label="Present password"/>
          <UButton type="submit" variant="link" class="primary" :loading="model?.busy==='Profile'">Save</UButton>
        </fieldset>
        <p v-if="model?.section==='Profile'" role="status">{{model.error || model.done}}</p>
      </form>
      <form class="card pad adminForm" @submit.prevent="save('Password',$event)" @input="mismatch=false">
        <h2>Password</h2>
        <fieldset :disabled="!model || !!model.busy">
          <div class="pair">
            <SecretField name="password" label="Present password"/>
            <SecretField label="New password" :min="15"/>
            <SecretField label="Confirm password" name="confirmation" :min="15"/>
          </div>
          <p v-if="mismatch" role="alert" class="red">Passwords do not match.</p>
          <small>Your other sessions end.</small>
          <UButton type="submit" variant="link" class="primary" :loading="model?.busy==='Password'">Change password</UButton>
        </fieldset>
        <p v-if="model?.section==='Password'" role="status">{{model.error || model.done}}</p>
      </form>
      <div class="card pad between wrap">
        <h2>Two-factor login</h2><span class="badge">{{access?.enabled?'On':'Off'}}</span>
        <UButton variant="link" class="btn" :disabled="!access" @click="emit('twoFactor',access.enabled?'disable':'enable')">Turn {{access?.enabled?'off':'on'}}</UButton>
      </div>
      <div v-if="!model||model.canNotify" class="card pad adminForm">
        <h2>Notifications</h2>
        <USwitch class="rSwitch" label="Email me about problems" :model-value="!!me?.notify" :disabled="!model?.emailReady || !!model.busy" @update:model-value="emit('save','Notifications',{notify:$event})"/>
        <p>{{me?.Sites==='All sites'?'All sites and the server':me?.Sites?.join(', ')}}</p>
        <small v-if="!model?.emailReady">An administrator has to set up email first.</small>
        <p v-if="model?.section==='Notifications'" role="status">{{model.error || model.done}}</p>
      </div>
      <div class="card">
        <div class="between pad wrap"><h2>Sessions</h2>
          <UButton class="btn" variant="link" :disabled="!model?.sessions?.some(x=>!x.current) || !!model.busy" @click="emit('save','End all others',{})">End all others</UButton>
        </div>
        <table class="adminList">
          <thead><tr><th>Browser</th><th>Address</th><th>Last used</th><th></th></tr></thead>
          <tbody><tr v-for="r in model?.sessions" :key="r.id">
            <td data-label="Browser">{{r.browser}}</td><td data-label="Address">{{r.address}}</td>
            <td data-label="Last used">{{localTime(r.lastUsed)}}</td>
            <td class="actions"><UButton class="link" variant="link" :disabled="!!model.busy" @click="emit('save','End',{id:r.id})">End</UButton></td>
          </tr></tbody>
        </table>
        <p v-if="model?.section?.startsWith('End')" role="status" class="pad">{{model.error || model.done}}</p>
      </div>
    </template>
  </div>
</template>
