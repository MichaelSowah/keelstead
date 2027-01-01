<script setup>
import {onMounted,ref} from 'vue'
const props=defineProps({model:Object,group:String,staging:Boolean,version:String,php:String})
const emit=defineEmits(['back','search','choose','upload'])
const query=ref('')
const search=ref()
onMounted(()=>search.value?.focus())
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
        <input class="taskInput" type="search" v-model.trim="query" ref="search"/>
      </label>
      <UButton class="btn taskGap" type="submit" variant="link" :loading="model.busy">Search</UButton>
      <p v-if="model.error" class="red" role="alert">{{model.error}}</p>
      <p v-else-if="model.busy" role="status">Loading…</p>
      <p v-else-if="!model.results.length && model.searched !== false" class="empty">No results</p>
      <div v-else v-for="item in model.results" :key="item.id" class="packageLine">
        <div class="between wrap">
          <div><strong>{{item.name}}</strong> {{item.version}}<p>{{item.author}}</p></div>
          <UButton class="btn" variant="link" :disabled="!!item.php || !!item.wordpress" @click="$emit('choose',item)">{{item.dependency?.length?'Add both':'Choose'}}</UButton>
        </div>
        <small v-if="item.testedHere">Tested with {{version}}</small>
        <p v-else-if="item.testedHere===false" class="banner">Its author has not tested it with WordPress {{version}}.</p>
        <p v-if="item.php" class="red">It needs PHP {{item.php}} or newer. This site has {{php}}.</p>
        <p v-if="item.wordpress" class="red">It needs WordPress {{item.wordpress}} or newer. This site has {{version}}.</p>
        <p v-if="item.dependency?.length">It also needs {{item.dependency.join(', ')}}.</p>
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
