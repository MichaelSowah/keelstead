<script setup>
import {computed,ref} from 'vue'
import {vFocusFirst} from './focusFirst.js'
import {isLast,lastAdmin,onSite,roles,takeFields} from './team.js'
import SecretField from './SecretField.vue'
import ConfirmFields from './ConfirmFields.vue'
const props=defineProps({model:Object,rows:Array,sites:Array,keys:Array,code:Boolean})
const emit=defineEmits(['open'])
const add='Add user', reset='Set a new password'
const cols=['Name','Email','Zone','Role','Sites','Status','Two-factor']
const nameField=ref(''),email=ref('')
const action=ref(''),person=ref(),role=ref(''),all=ref(false),chosen=ref([]),query=ref(''),missing=ref(false)
const admin=computed(()=>role.value==='Administrator')
const selected=computed(()=>props.sites.filter(a=>!a.staging && a.name.toLowerCase().includes(query.value.toLowerCase())))
const resources=computed(()=>props.sites.filter(a=>onSite(person.value,a)).flatMap(a=>[
  ['CI keys','Deployments','CI access',(props.keys||[]).filter(k=>k.siteId===a.id).map(k=>k.name)],
  ['SFTP accounts','Files & SSH','SSH & SFTP',a.ops?.sftp?.rows?.map(r=>r.username)],
  ['Database users','Database','Database users',a.db?.flatMap(db=>db.users?.map(r=>r.name)||[])]
].filter(r=>r[3]?.length).map(([label,page,part,names])=>({label,page,part,names,a}))))
function open(name,row){
  props.model.reset()
  action.value=name
  person.value=row
  nameField.value=row?.Name||''
  email.value=row?.Email||''
  role.value=row?.Role || 'User'
  all.value=row?.Sites==='All sites' && !admin.value
  chosen.value=Array.isArray(row?.Sites)?[...row.Sites]:[]
  query.value=''
  missing.value=false
}
async function save(e){
  const edit=action.value==='Edit'||action.value===add
  if(edit&&!admin.value&&!all.value&&!chosen.value.length){missing.value=true;return}
  const fields=takeFields(e.currentTarget)
  if(edit) Object.assign(fields,{Role:role.value,Sites:admin.value||all.value?'All sites':[...chosen.value]})
  if(await props.model.save(action.value,{...fields,id:person.value?.id}))action.value=''
}
</script>
<template>
  <p v-if="model?.loading" class="pad" role="status">Loading…</p>
  <p v-else-if="model?.readError" class="pad red" role="alert">{{model.readError}}</p>
  <form v-else-if="action" v-focus-first class="adminForm pad" autocomplete="off" @submit.prevent="save">
    <h3>{{action}} {{person?.Name}}</h3>
    <fieldset :disabled="!!model.busy">
      <div v-if="action===add||action==='Edit'" class="pair">
        <label class="taskField">Name<input class="taskInput" name="Name" v-model.trim="nameField" required pattern=".*\S.*"/></label>
        <label class="taskField">Email<input class="taskInput" name="Email" type="email" v-model.trim="email" required/></label>
      </div>
      <SecretField v-if="action===add||action===reset" generate :min="15">
        <small>At least 15 characters. Give it to this person yourself. Keelstead does not show it again.</small>
      </SecretField>
      <template v-if="action===add||action==='Edit'">
        <div class="choices">
          <strong>Role</strong>
          <label v-for="(hint,key) in roles" :key="key">
            <input type="radio" v-model="role" :value="key" :disabled="isLast(rows,person)"/>
            <span>{{key}}<small>{{hint}}</small></span>
          </label>
          <small v-if="isLast(rows,person)">{{lastAdmin}}</small>
          <p class="banner">Whoever can deploy can also read the variables and the database of this site with their own code.</p>
        </div>
        <div class="choices" @change="missing=false">
          <strong>Sites</strong>
          <label><input type="checkbox" :disabled="admin" :checked="admin||all" @change="all=$event.target.checked"/>All sites</label>
          <template v-if="!admin&&!all">
            <input type="search" class="taskInput" aria-label="Search sites" placeholder="Search…" v-model="query"/>
            <div class="choices siteChoices">
              <label v-for="a in selected" :key="a.id"><input type="checkbox" v-model="chosen" :value="a.name"/>{{a.name}}</label>
            </div>
            <p v-if="missing" class="red" role="alert">Choose at least one site.</p>
          </template>
        </div>
      </template>
      <template v-if="action==='Remove'">
        <p>Their sessions end now. Waiting jobs stop, a running one finishes.</p>
        <strong>These stay, and this person may know them:</strong>
        <UButton v-for="r in resources" variant="link" class="link" type="button" @click="emit('open',r)">{{r.a.name}} · {{r.label}} · {{r.names.join(', ')}}</UButton>
      </template>
      <ConfirmFields :code="code"/>
      <p v-if="model.error" class="red" role="alert">{{model.error}}</p>
      <div class="row wrap">
        <UButton variant="link" class="btn" type="button" @click="open('')">Cancel</UButton>
        <UButton variant="link" :class="action==='Remove'?'btn red':'primary'" type="submit" :loading="!!model.busy">{{action==='Edit'?'Save':action}}</UButton>
      </div>
    </fieldset>
  </form>
  <template v-else>
    <div class="pad row wrap">
      <UButton class="primary" variant="link" :disabled="!model" @click="open(add)">Add user</UButton>
      <small v-if="!model">Not connected yet</small>
      <p v-if="model?.done" role="status">{{model.done}}</p>
    </div>
    <table class="adminList teamList">
      <thead><tr><th v-for="k in cols">{{k}}</th><th>Actions</th></tr></thead>
      <tbody>
        <tr v-for="p in rows" :key="p.id||p.Email">
          <td v-for="k in cols" :data-label="k" :key="k">
            <span v-if="k==='Status'" class="badge" :class="{neutral:p.Status==='Disabled'}">{{p.Status}}</span>
            <template v-else-if="k==='Two-factor'">{{p.otp?'On':'Off'}}</template>
            <template v-else>{{Array.isArray(p[k])?p[k].join(', '):p[k]}}</template>
          </td>
          <td class="actions">
            <div class="row wrap">
              <UButton v-for="op in ['Edit',reset,p.Status==='Active'?'Disable':'Enable','Turn off two-factor login','Remove']" :key="op"
                variant="link" class="link" :class="{red:op==='Remove'}"
                :disabled="!model||op==='Turn off two-factor login'&&!p.otp||isLast(rows,p)&&['Remove','Disable'].includes(op)"
                @click="open(op,p)">{{op}}</UButton>
            </div>
            <small v-if="isLast(rows,p)">{{lastAdmin}}</small>
          </td>
        </tr>
      </tbody>
    </table>
  </template>
</template>
<style scoped>.siteChoices{max-height:230px;overflow:auto}</style>
