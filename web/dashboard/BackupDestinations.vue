<script setup>
import {ref,computed,watch} from 'vue'
import {vFocusFirst} from './focusFirst.js'
import {providers} from './server.js'
import {localTime,takeFields} from './team.js'
import CopyCommand from './CopyCommand.vue'
import SecretField from './SecretField.vue'
import ConfirmFields from './ConfirmFields.vue'
const props=defineProps({model:Object,rows:Array,code:Boolean})
const edit=ref(''),d=ref(),known=ref(''),confirmed=ref(false)
const disabled=computed(()=>!props.model||!!props.model.busy)
const editing=computed(()=>['Edit','Add destination'].includes(edit.value))
const address=computed(()=>d.value?.Type==='SFTP'?d.value.server+':'+d.value.port:d.value?.endpoint||d.value?.address)
const fingerprint=computed(()=>d.value?.Type==='SFTP'&&d.value.server&&address.value!==known.value)
watch(address,()=>confirmed.value=false)
function defaults(Type){
  if(Type==='S3')return {provider:'Amazon',endpoint:providers.Amazon,region:'',bucket:'',folder:''}
  if(Type==='SFTP')return {server:'',port:22,user:'',folder:'',auth:'Password'}
  return {address:'',user:''}
}
function open(op,row){
  props.model.reset()
  edit.value=op
  d.value=row?{...row}:{Name:'',Type:'S3',keep:'Always',...defaults('S3')}
  known.value=row?.Type==='SFTP'?row.Address:''
  confirmed.value=false
}
function change(type){
  const {id,Name,keep}=d.value
  d.value={id,Name,Type:type,keep,...defaults(type)}
}
async function submit(e){
  const action=editing.value?'Test and save':edit.value
  const fields=takeFields(e.currentTarget)
  if(fingerprint.value)fields.fingerprint=props.model.fingerprint
  if(await props.model.save('Destinations',action,{...fields,destination:{...d.value,Address:address.value}}))edit.value=''
}
</script>
<template>
  <p class="pad" v-if="model?.loading">Loading…</p>
  <p class="pad red" v-else-if="model?.readError" role="alert">{{model.readError}}</p>
  <template v-else>
    <form v-if="edit" class="adminForm pad" v-focus-first autocomplete="off" @submit.prevent="submit">
      <fieldset :disabled="disabled">
        <h3>{{edit}} {{d.Name}}</h3>
        <template v-if="editing">
          <div class="pair">
            <label class="taskField">Name<input class="taskInput" name="name" required v-model.trim="d.Name"/></label>
            <label class="taskField">Type<select class="taskInput" aria-label="Type" :value="d.Type" @change="change($event.target.value)">
              <option>S3</option><option>SFTP</option><option>WebDAV</option>
            </select></label>
          </div>
          <div :key="d.Type" class="pair">
            <template v-if="d.Type==='S3'">
              <label class="taskField">Provider<select class="taskInput" aria-label="Provider" v-model="d.provider" @change="d.endpoint=providers[d.provider]">
                <option v-for="(_,name) in providers">{{name}}</option>
              </select></label>
              <label class="taskField">Endpoint<input class="taskInput" v-model.trim="d.endpoint" required/></label>
              <label class="taskField">Region<input class="taskInput" name="region" v-model.trim="d.region" required/></label>
              <label class="taskField">Bucket<input class="taskInput" name="bucket" v-model.trim="d.bucket" required/></label>
              <SecretField label="Access key" name="accessKey" :optional="!!d.id"/>
              <SecretField label="Secret key" name="secretKey" :optional="!!d.id"/>
            </template>
            <template v-else>
              <label v-if="d.Type==='WebDAV'" class="taskField">Address<input type="url" class="taskInput" name="address" v-model.trim="d.address" required/></label>
              <template v-else>
                <label class="taskField">Server<input name="server" class="taskInput" v-model.trim="d.server" required/></label>
                <label class="taskField">Port<input class="taskInput" type="number" min="1" max="65535" v-model.number="d.port" required/></label>
              </template>
              <label class="taskField">User<input name="user" class="taskInput" v-model.trim="d.user" required/></label>
              <label v-if="d.Type==='SFTP'" class="taskField">Authentication<select class="taskInput" aria-label="Authentication" v-model="d.auth"><option>Password</option><option>Public key</option></select></label>
              <SecretField v-if="d.auth!=='Public key'" name="remotePassword" :optional="!!d.id"/>
            </template>
            <label v-if="d.Type!=='WebDAV'" class="taskField">Folder<input class="taskInput" v-model.trim="d.folder"/></label>
            <label class="taskField">Keep copies<select v-model="d.keep" class="taskInput" aria-label="Keep copies">
              <option>Always</option><option v-for="days in [7,14,30,90]">{{days}} days</option>
            </select></label>
          </div>
          <small v-if="d.id">Saved</small>
          <p v-if="d.keep!=='Always'" class="banner">The saved access can then also delete. The newest two always stay.</p>
          <CopyCommand v-if="d.auth==='Public key'" :command="model.publicKey"/>
          <label v-if="fingerprint"><input type="checkbox" required v-model="confirmed"/> Confirm fingerprint · {{model.fingerprint}}</label>
        </template>
        <ConfirmFields v-if="editing||edit==='Remove'" :code="code"/>
        <p role="status" v-if="model.step">
          <template v-for="(step,i) in ['Write','Read back','Compare']"><template v-if="i"> · </template><strong v-if="model.step===step">{{step}}</strong><span v-else>{{step}}</span></template>
        </p>
        <p v-if="model.error" class="red" role="alert">{{model.error}}</p>
        <div class="row wrap"><UButton variant="link" class="btn" type="button" @click="open('')">Cancel</UButton>
          <UButton variant="link" class="primary" type="submit" :loading="!!model.busy">{{editing?'Test and save':edit}}</UButton></div>
      </fieldset>
    </form>
    <template v-else>
      <div class="pad row wrap">
        <UButton class="primary" variant="link" :disabled="!model" @click="open('Add destination')">Add destination</UButton>
        <small v-if="!model">Not connected yet</small>
        <span role="status" v-if="model?.section==='Destinations'&&model.done">{{model.step?'Write · Read back · Compare · ':''}}{{model.done}}</span>
      </div>
      <p v-if="!rows?.length" class="pad">Backups stay only on this server. Add a destination to copy them elsewhere.</p>
      <table v-else class="adminList">
        <thead><tr><th v-for="c in ['Name','Type','Address','Keep copies','Last copy','Status','Actions']">{{c}}</th></tr></thead>
        <tbody><tr v-for="r in rows" :key="r.id||r.Name">
          <td data-label="Name">{{r.Name}}</td><td data-label="Type">{{r.Type||r.Provider}}</td>
          <td data-label="Address">{{r.Address||'—'}}</td><td data-label="Keep copies">{{r.keep||'—'}}</td>
          <td data-label="Last copy">{{r.last?localTime(r.last):'Never'}}</td><td data-label="Status">{{r.Status}}</td>
          <td class="actions"><div class="row wrap">
            <UButton v-for="op in ['Edit','Test','Back up now','Remove']" class="link" variant="link" :disabled="disabled||op==='Remove'&&!!model.inUse(r.Name)" @click="open(op,r)">{{op}}</UButton>
          </div><small v-if="model?.inUse(r.Name)">Schedules · {{model.inUse(r.Name)}}</small></td>
        </tr></tbody>
      </table>
    </template>
    <p class="pad">Backups are encrypted before they leave. You need your recovery key to open them.</p>
  </template>
</template>
