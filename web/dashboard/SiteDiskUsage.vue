<script setup>
import {ref} from 'vue'
import {size,siteDiskColumns} from './server.js'
import {takeFields} from './team.js'
import ConfirmFields from './ConfirmFields.vue'
import {vFocusFirst} from './focusFirst.js'
const props=defineProps({model:Object,code:Boolean})
const site=ref(null),limit=ref('')
function edit(a){
  props.model.reset()
  site.value=a
  limit.value=a.diskLimit??''
}
async function save(e){
  if(await props.model.save('Disk limits','Save',{...takeFields(e.currentTarget),site:site.value,limit:limit.value===''?null:limit.value}))site.value=null
}
</script>
<template>
  <div class="serverPanelHead"><h2>Sites</h2></div>
  <form v-if="site" class="pad adminForm" v-focus-first @submit.prevent="save">
    <fieldset :disabled="!!model.busy">
      <h3>Disk limits · {{site.name}}</h3>
      <label class="taskField">Limit (GB)<input class="taskInput" name="limit" type="number" min="0.01" step="0.01" v-model.number="limit"/></label>
      <p>Counts uploads and versions. It does not stop an application that writes by itself.</p>
      <ConfirmFields :password="false" :code="code"/>
      <p v-if="model.error" class="red" role="alert">{{model.error}}</p>
      <div class="row"><UButton type="button" class="btn" variant="link" @click="site=null">Cancel</UButton>
      <UButton class="primary" variant="link" type="submit" :loading="!!model.busy">Save</UButton></div>
    </fieldset>
  </form>
  <template v-else>
    <p v-if="!model" class="pad"><UButton variant="link" class="btn" disabled>Disk limits</UButton> Not connected yet</p>
    <p v-else-if="model.section==='Disk limits'" role="status" class="pad">{{model.done}}</p>
    <table class="adminList">
      <thead><tr><th>Site</th><th v-for="k in siteDiskColumns">{{k}}</th><th>Total</th><th>Limit</th></tr></thead>
      <tbody><tr v-for="row in model?.storage.rows" :key="row.site.id">
        <td data-label="Site">{{row.site.name}}</td><td v-for="k in siteDiskColumns" :data-label="k">{{size(row[k])}}</td>
        <td data-label="Total">{{size(row.Total)}}</td>
        <td data-label="Limit"><div>{{row.site.diskLimit?size(row.site.diskLimit):'—'}} <UButton variant="link" class="link" @click="edit(row.site)">Disk limits</UButton></div></td>
      </tr></tbody>
    </table>
  </template>
</template>
