<script setup>
import {countdown} from './server.js'
import {ref,watch} from 'vue'
const props=defineProps({model:Object})
const sending=ref(false),error=ref('')
watch(()=>props.model?.pending,()=>error.value='')
async function settle(keep){
  const model=props.model
  if(sending.value||model.settling||!model.pending)return
  const pending=model.pending
  sending.value=true
  error.value=''
  try{
    await model.settle(keep)
  }catch(e){
    if(pending===model.pending)error.value=e.message||String(e)
  }finally{sending.value=false}
}
</script>
<template>
  <!-- Not an aside: that is the navigation, which is hidden in a narrow window. -->
  <div v-if="model?.pending" role="alert" class="firewallBar card pad row wrap">
    <div><strong>New rules are active. Keep them?</strong><p>Without an answer they are undone in {{countdown(model.seconds)}}.</p>
      <p v-if="error||model.settleError" class="red">{{error||model.settleError}}</p>
    </div>
    <UButton class="primary" variant="link" :disabled="sending||!!model.settling" @click="settle(true)">Keep</UButton>
    <UButton class="btn" variant="link" :disabled="sending||!!model.settling" @click="settle(false)">Undo now</UButton>
  </div>
</template>
<style scoped>
.firewallBar{position:fixed;bottom:24px;left:50%;transform:translateX(-50%);width:min(630px,94vw);z-index:110;gap:12px;box-shadow:0 5px 28px #0003;border:2px solid var(--blue)}
.firewallBar div{flex:1 1 320px}
</style>
