<script setup>
import {proxyProblem,privateWarning} from './proxy.js'
defineProps({result:Object})
</script>
<template>
  <p v-if="result?.checking" role="status">Checking…</p>
  <p v-else-if="proxyProblem(result)" class="red" role="alert">{{proxyProblem(result)}}</p>
  <template v-else-if="result?.address">
    <p role="status">Pinned address · {{result.address}}</p>
    <p v-if="result.private" class="banner">{{privateWarning}}</p>
  </template>
</template>
