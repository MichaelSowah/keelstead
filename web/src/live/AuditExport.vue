<script setup>
import { ref, onBeforeUnmount } from 'vue'
import { validID } from '../api'
const { model } = defineProps({model: {type:Object,required:true}})
const emit=defineEmits(['close'])
const password=ref(''),error=ref(''),count=ref(0),done=ref(false)
const controller=new AbortController()
onBeforeUnmount(()=>{controller.abort();password.value=''})
async function save(){
  if(model.sending || !password.value) return
  model.sending=true
  count.value=0
  error.value=''
  const {signal}=controller
  const chunks=[]
  try {
    const {exportId,planDigest}=await model.read('preview',signal,{})
    if (!validID(exportId)||!/^[a-f0-9]{64}$/.test(planDigest)) throw new Error()
    const key=crypto.randomUUID()
    const verification=model.send('reauth',exportId,signal,{operation:'audit-export',environmentId:exportId,planDigest,password:password.value},key)
    password.value=''
    await verification
    let page=await model.read('',signal,{exportId,planDigest},key)
    const total=page.total
    if(!Number.isSafeInteger(total)||total<0) throw new Error()
    for(;;){
      signal.throwIfAborted()
      if(total!==page.total || typeof page.cursor!=='string' || typeof page.text!=='string' ||
        (page.text && !page.text.endsWith('\n'))) throw new Error()
      const lines=page.text.split('\n').slice(0,-1)
      for(const line of lines) if(!JSON.parse(line)?.event) throw new Error()
      count.value+=lines.length
      if(page.sent!==count.value || count.value>total || (!!page.cursor)!==(count.value<total) ||
        (!lines.length && total)) throw new Error()
      chunks.push(page.text)
      if(!page.cursor) break
      page=await model.read('page',signal,{cursor:page.cursor})
    }
    const link=document.createElement('a')
    const url=URL.createObjectURL(new Blob(chunks,{type:'application/x-ndjson'}))
    link.href=url
    link.download='keelstead-audit.jsonl'
    link.click()
    setTimeout(()=>URL.revokeObjectURL(url),1000)
    done.value=true
  } catch(e) {
    if(!signal.aborted)error.value=e.code==='reauth_denied'?'Check your password.':'Export incomplete. No file was saved. Start again to download the entire window.'
  }finally{password.value='';model.sending=false}
}
</script>
<template>
  <form @submit.prevent="save">
    <p>Download up to 90 days of audit events and 24 hours of aggregated denials as JSON Lines. The file includes operator, request and job IDs. Keep it private.</p>
    <p v-if="done" role="status">Download started · {{count}} records</p>
    <p v-else-if="model.sending" role="status">Preparing download · {{count}} records</p>
    <label v-else>Operator password<UInput type="password" class="controlField" v-model="password" required autocomplete="current-password"/></label>
    <p v-if="error" class="red" role="alert">{{error}}</p>
    <div class="end">
      <UButton class="btn" variant="link" color="neutral" type="button" @click="emit('close')">{{done?'Done':'Cancel'}}</UButton>
      <UButton v-if="!done" class="primary" type="submit" :disabled="!password || model.sending">Download JSONL</UButton>
    </div>
  </form>
</template>
