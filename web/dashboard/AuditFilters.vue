<script setup>
defineProps({people:Array,sites:Array,filter:Object})
</script>
<template>
  <div class="pad adminForm"><div class="pair">
    <label class="taskField">Person<select class="taskInput" aria-label="Person" v-model="filter.person">
      <option value="">All</option><option v-for="person in people" :key="person">{{person}}</option>
    </select></label>
    <label class="taskField">Site<select class="taskInput" aria-label="Site" v-model="filter.site">
      <option value="">All sites</option><option v-for="site in sites" :key="site">{{site}}</option>
    </select></label>
  </div></div>
</template>
