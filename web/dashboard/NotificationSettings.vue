<script setup>
import {ref,computed,onBeforeUnmount} from 'vue'
import {services,events} from './alerts.js'
import {draftField,localTime,takeFields} from './team.js'
import SecretField from './SecretField.vue'
import ConfirmFields from './ConfirmFields.vue'
const props=defineProps({model:Object,code:Boolean})
const m=computed(()=>props.model)
const service=draftField(()=>m.value?.email?.service||services[0])
const server=draftField(()=>m.value?.email?.server||'')
const port=draftField(()=>Number(m.value?.email?.port||587))
const user=draftField(()=>m.value?.email?.user||'')
const from=draftField(()=>m.value?.email?.from||'')
function resetEmail(){
  for(const field of [service,server,port,user,from])field.value=undefined
}
const smtp=computed(()=>service.value==='Other (SMTP)')
const editing=ref(''), slack=ref('')
onBeforeUnmount(()=>{if(m.value)m.value.test=null})
const disabled=computed(()=>!m.value||!!m.value.busy)
function open(field,action=''){
  m.value.test=null
  m.value.reset()
  editing.value=slack.value=''
  if(field==='Email'){resetEmail();editing.value=action}
  else slack.value=action
}
function invalidate(){
  if(!m.value.email)editing.value='replace'
  m.value.test=null
  m.value.done=m.value.error=''
}
async function submit(section,action,e){
  const values=takeFields(e.currentTarget)
  if(await m.value.save(section,action,values)&&action!=='Send test'){
    if(section==='Email')resetEmail()
    editing.value=slack.value=''
  }
}
</script>
<template>
  <div class="pad adminForm">
    <p v-if="model?.loading" role="status">Loading…</p>
    <p v-else-if="model?.readError" role="alert">{{model.readError}}</p>
    <template v-else>
      <small v-if="!m">Not connected yet</small>
      <p v-if="m?.failure" class="banner" role="alert"><strong>Alerts are not arriving</strong> · {{m.failure.reason}} · {{localTime(m.failure.time)}}</p>
      <h3>Email</h3>
      <div v-if="m?.email&&!editing" class="row wrap">
        <span>{{m.email.service}} · {{m.email.from}}</span><span class="badge">Saved</span>
        <UButton variant="link" class="btn" @click="open('Email','replace')">Replace key</UButton>
        <UButton variant="link" class="link red" @click="open('Email','Remove')">Remove</UButton>
      </div>
      <form v-else class="adminForm" autocomplete="off" @submit.prevent="submit('Email',editing==='Remove'?'Remove':m.test?'Save':'Send test',$event)">
        <fieldset :disabled="disabled">
          <div v-if="editing!=='Remove'" class="pair" @input="invalidate">
            <label class="taskField">Service<select name="service" class="taskInput" aria-label="Service" v-model="service" @change="invalidate"><option v-for="item in services">{{item}}</option></select></label>
            <template v-if="smtp">
              <label class="taskField">Server<input name="server" class="taskInput" required v-model="server"/></label>
              <label class="taskField">Port<select class="taskInput" name="port" v-model.number="port"><option v-for="n in [587,465,2525]" :value="n">{{n}}</option></select></label>
              <label class="taskField">User<input name="user" class="taskInput" required v-model="user"/></label>
              <SecretField name="smtpPassword" :optional="!!m?.test"/>
            </template>
            <SecretField v-else :key="service" name="key" label="API key" :optional="!!m?.test"/>
            <label class="taskField">From<input type="email" class="taskInput" name="from" required v-model="from"/>
              <small v-if="!smtp">Confirm this address at {{service}} first.</small></label>
          </div>
          <ConfirmFields v-if="m?.test || editing==='Remove'" :code="code"/>
          <div class="row wrap">
            <UButton v-if="editing && m?.email" variant="link" class="btn" type="button" @click="open('Email')">Cancel</UButton>
            <UButton v-if="editing==='Remove'" variant="link" class="btn red" type="submit">Remove</UButton>
            <template v-else>
              <UButton class="btn" variant="link" type="submit" :disabled="!!m?.test" :loading="m?.busy==='Send test'&&m.section==='Email'">Send test</UButton>
              <UButton class="primary" variant="link" type="submit" :disabled="!m?.test" :loading="m?.busy==='Save'">Save</UButton>
            </template>
          </div>
        </fieldset>
      </form>
      <p v-if="m?.section==='Email'" role="status" :class="{red:m.error}">{{m.error||m.done}}</p>
      <h3>Slack</h3>
      <div v-if="!slack" class="row wrap">
        <template v-if="m?.slack">
          <span class="badge">Connected</span>
          <UButton variant="link" class="btn" :disabled="disabled" @click="m.save('Slack','Send test')">Send test</UButton>
          <UButton variant="link" class="link red" :disabled="disabled" @click="open('Slack','Disconnect')">Disconnect</UButton>
        </template>
        <UButton v-else variant="link" class="btn" :disabled="disabled" @click="open('Slack','Connect')">Connect</UButton>
      </div>
      <form v-else @submit.prevent="submit('Slack',slack,$event)">
        <fieldset :disabled="disabled">
          <SecretField v-if="slack==='Connect'" name="webhook" label="Webhook address"><small>Make it in Slack under Incoming Webhooks.</small></SecretField>
          <ConfirmFields :code="code"/>
          <div class="row wrap"><UButton type="button" variant="link" class="btn" @click="open('Slack')">Cancel</UButton>
          <UButton type="submit" variant="link" class="primary" :loading="!!m.busy">{{slack}}</UButton></div>
        </fieldset>
      </form>
      <p v-if="m?.section==='Slack'" role="status" :class="{red:m.error}">{{m.error||m.done}}</p>
      <h3>What to report</h3>
      <div v-for="item in events" :key="item">
        <USwitch class="rSwitch" :label="item" :disabled="disabled" :model-value="m?.events?.[item]??true" @update:model-value="m.save('What to report','Save',{name:item,value:$event})"/>
        <small v-if="item==='A site is down'">Each site can switch this off in its Settings.</small>
      </div>
      <p v-if="m?.section==='What to report'" role="status">{{m.error||m.done}}</p>
      <p>A server that is down cannot send anything. Let a service outside watch it too.</p>
    </template>
  </div>
</template>
