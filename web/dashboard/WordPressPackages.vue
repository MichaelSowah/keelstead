<script setup>
import {ref} from 'vue'
const props=defineProps({model:Object,group:String,staging:Boolean,version:String,php:String})
const emit=defineEmits(['back','search','choose','upload'])
const query=ref('')
function upload(e) {
  const file=e.target.files[0]
  if(file) emit('upload',file)
  e.target.value=''
}
</script>
<template>
  <div class="flowNarrow">
    <UButton variant="link" class="link backLink" @click="$emit('back')"><Icon name="arrow-left"/>WordPress</UButton>
    <h1>{{group==='Plugins'?'Add a plugin':'Add a theme'}}</h1>
    <p v-if="staging" class="banner">Keelstead gets the package. wp-admin on a copy has no connection to the internet.</p>
    <form class="card pad" @submit.prevent="$emit('search',query)">
      <label class="taskField">Name or address at wordpress.org
        <input class="taskInput" type="search" v-model.trim="query" autofocus/>
      </label>
      <UButton class="btn taskGap" type="submit" variant="link" :loading="model.busy">Search</UButton>
      <p v-if="model.error" class="red" role="alert">{{model.error}}</p>
      <p v-else-if="model.busy" role="status">Loading…</p>
      <p v-else-if="!model.results.length" class="empty">No results</p>
      <div v-else v-for="item in model.results" :key="item.name" class="packageLine">
        <div class="between wrap">
          <div><strong>{{item.name}}</strong> {{item.version}}<p>{{item.author}}</p></div>
          <UButton class="btn" variant="link" :disabled="!!item.php" @click="$emit('choose',item)">{{item.dependency?'Add both':'Choose'}}</UButton>
        </div>
        <small v-if="item.tested">Tested with {{item.tested}}</small>
        <p v-else class="banner">Its author has not tested it with WordPress {{version}}.</p>
        <p v-if="item.php" class="red">It needs PHP {{item.php}} or newer. This site has {{php}}.</p>
        <p v-if="item.dependency">It also needs WooCommerce.</p>
      </div>
      <label class="taskField packageLine">Upload a ZIP
        <input class="taskInput" type="file" accept=".zip" :disabled="model.busy" @change="upload"/>
      </label>
      <p v-if="model.uploadError" role="alert" class="red">{{model.uploadError}}</p>
    </form>
  </div>
</template>
<style scoped>
.packageLine {border-top:1px solid var(--line);margin-top:16px;padding-top:16px;overflow-wrap:anywhere}
.packageLine p,.packageLine small{margin-top:4px}
</style>
