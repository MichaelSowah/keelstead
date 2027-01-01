<script setup>
import {computed} from 'vue'
import {draftField,takeFields,zone} from './team.js'
import {lines,ipBits,network} from './protection.js'
import CopyCommand from './CopyCommand.vue'
import SecretField from './SecretField.vue'
import ConfirmFields from './ConfirmFields.vue'
const props=defineProps({model:Object,code:Boolean,people:Array})
const m=computed(()=>props.model)
const domain=draftField(()=>m.value?.domain||'')
const basic=draftField(()=>!!m.value?.basic)
const user=draftField(()=>m.value?.user||'')
const restricted=draftField(()=>!!m.value?.networks?.length)
const networks=draftField(()=>m.value?.networks?.join('\n')||'')
const timeout=draftField(()=>m.value?.timeout||30)
const blocked=computed(()=>!m.value||!!m.value.busy)
const addresses=computed(()=>restricted.value?lines(networks.value):[])
const bad=computed(()=>restricted.value&&(!addresses.value.length||addresses.value.some(x=>!ipBits(x)&&!network(x))))
const expiry=computed(()=>m.value?.expires&&new Date(m.value.expires).toLocaleDateString('en-GB',{day:'numeric',month:'long',year:'numeric',timeZone:zone.value}))
const steps=['Domain points here','Certificate','Address answers']
function add(){networks.value=lines(networks.value+'\n'+m.value.myAddress).join('\n')}
function send(action,event){
  if(blocked.value)return
  const data=takeFields(event.currentTarget)
  if(action==='Turn on')data.domain=domain.value
  if(action==='Save')Object.assign(data,{basic:basic.value,networks:addresses.value,timeout:timeout.value})
  m.value.save(action,data)
}
</script>
<template>
  <div class="pad adminForm">
    <p v-if="model?.loading" role="status">Loading…</p>
    <p v-else-if="model?.readError" role="alert">{{model.readError}}</p>
    <template v-else>
      <p v-if="!m">Not connected yet</p>
      <div><div class="accessTitle"><h3>Tunnel</h3><span class="badge">On</span></div>
        <CopyCommand :command="m?.command||'—'" :disabled="!m"/>
      </div>
      <form class="adminForm" @submit.prevent="send(m.on?'Turn off':'Turn on',$event)">
        <h3>Public address</h3>
        <fieldset :disabled="blocked">
          <label class="taskField">Panel domain<input class="taskInput" required name="domain" v-model.trim="domain" :readonly="m?.on" autocapitalize="none"/></label>
          <p v-if="m?.step" role="status">
            <template v-for="(step,i) in steps" :key="step">
              <span v-if="i"> · </span><span :class="{red:m.step===step&&m.error,selected:m.step===step}">{{step}}</span>
            </template>
          </p>
          <p v-if="m?.error&&m.section!=='Save'" role="alert" class="red">{{m.error}}</p>
          <template v-if="m?.on">
            <p>HTTPS certificate valid until {{expiry}}. Renews automatically.</p>
            <p>Sessions on this address end. The tunnel still works.</p>
          </template>
          <ConfirmFields :code="code" :password="!m?.on"/>
          <UButton type="submit" variant="link" :class="m?.on?'btn red':'primary'" :loading="!!m?.busy&&m.section!=='Save'">{{m?.on?'Turn off':'Turn on'}}</UButton>
        </fieldset>
      </form>
      <div v-if="domain">
        <h3>Private previews</h3>
        <p>Point *.{{domain}} here too to open private sites without the tunnel.</p>
        <span v-if="m?.on" class="badge" :class="{neutral:!m.wildcard}">{{m.wildcard?'On':'Off'}}</span>
      </div>
      <form class="adminForm" autocomplete="off" @submit.prevent="send('Save',$event)">
        <h3>More protection</h3>
        <fieldset :disabled="blocked">
          <div>
            <USwitch class="rSwitch" v-model="basic" label="Basic authentication"/>
            <small>One login for the whole team, asked before the sign-in page.</small>
          </div>
          <div v-if="basic" class="pair">
            <label class="taskField">User<input class="taskInput" name="user" v-model.trim="user" required/></label>
            <SecretField name="basicPassword" generate :optional="m.basic"><small v-if="m.basic">Saved</small></SecretField>
          </div>
          <USwitch class="rSwitch" v-model="restricted" label="Only these networks"/>
          <template v-if="restricted">
            <textarea class="taskInput" v-model="networks" aria-label="Only these networks" required rows="4"></textarea>
            <small>One address or network per line.</small>
            <p v-if="bad&&networks" role="alert" class="red">Enter an IPv4 or IPv6 address or network.</p>
            <UButton type="button" class="btn" variant="link" :disabled="!m?.myAddress" @click="add">Add my address</UButton>
          </template>
          <div>
            <div class="accessTitle"><strong>Two-factor login</strong>
              <span v-if="people" class="count">{{people.filter(x=>x.otp).length}} / {{people.length}}</span>
            </div>
            <p>Each person turns it on in Account settings.</p>
          </div>
          <label class="taskField">Session timeout<select class="taskInput" v-model.number="timeout" aria-label="Session timeout">
            <option v-for="n in [15,30,60]" :value="n">{{n}} minutes</option>
          </select><small>Without activity. After 12 hours everybody signs in again.</small></label>
          <ConfirmFields :code="code"/>
          <UButton type="submit" variant="link" class="primary" :disabled="bad" :loading="m?.busy&&m.section==='Save'">Save</UButton>
          <p v-if="m?.section==='Save'" role="status" :class="{red:m.error}">{{m.error||m.done}}</p>
        </fieldset>
      </form>
    </template>
  </div>
</template>

<style scoped>
.accessTitle{display:flex;align-items:center;gap:8px}
.accessTitle h3,.accessTitle .badge,.accessTitle .count{margin:0;width:fit-content}
</style>
