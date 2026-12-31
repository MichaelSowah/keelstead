<script setup>
import WordPressChanges from './WordPressChanges.vue'
defineProps({model:Object,site:Object})
defineEmits(['back','apply','stage','activate','remove'])
</script>
<template>
  <div class="flowNarrow">
    <UButton class="link backLink" variant="link" @click="$emit('back')"><Icon name="arrow-left"/>{{site.name}}</UButton>
    <h1>Deploy update</h1>
    <section class="card pad">
      <h2>WordPress</h2>
      <WordPressChanges :changes="model.changes" :busy="model.busy" @remove="$emit('remove',$event)" @activate="(...args)=>$emit('activate',...args)"/>
      <p v-if="model.error" role="alert" class="red">{{model.error}}</p>
      <div class="taskGap row wrap">
        <UButton variant="link" class="btn" :disabled="!model.changes.length||model.busy" @click="$emit('stage')">Try in staging</UButton>
        <UButton variant="link" class="primary" :disabled="!model.changes.length" :loading="model.busy" @click="$emit('apply')">Deploy</UButton>
      </div>
    </section>
  </div>
</template>
