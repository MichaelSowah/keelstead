<script setup>
import {intervals} from './alerts.js'
defineProps({site:Object,model:Object,denied:Boolean})
</script>
<template>
  <section class="card pad bottom adminForm">
    <label class="taskField">Check that it is up
      <select class="taskInput" aria-label="Check that it is up" :disabled="!model || denied || !!model.busy" :value="site.checkInterval||intervals[1]"
        @change="model.save('Check that it is up','Save',{site,value:$event.target.value})">
        <option v-for="value in intervals">{{value}}</option>
      </select>
    </label>
    <small v-if="denied">Your role cannot do this.</small>
    <small v-else-if="!model">Not connected yet</small>
    <p v-else-if="model.section==='Check that it is up'" role="status">{{model.error||model.done}}</p>
  </section>
</template>
