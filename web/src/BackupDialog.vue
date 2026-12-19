<script setup lang="ts">
import { ref } from 'vue'
import type { Environment } from './api'
import type { Intent } from './backups'

const props = defineProps<{ site: Environment; retry?: Intent; disabled: boolean; initiallyOpen?: boolean }>()
const emit = defineEmits<{ confirm: [id: string, revision: number, retry?: Intent] }>()
const open = ref(!!props.initiallyOpen)
function confirm() {
  if (!open.value || props.disabled) return
  open.value = false
  emit('confirm', props.site.id, props.retry?.revision ?? props.site.revision, props.retry)
}
</script>

<template>
  <UModal v-model:open="open" :title="retry ? 'Retry this backup request?' : 'Back up ' + site.domain + '?'"
    :description="retry ? 'Keelstead will reuse the original request ID. If accepted earlier, the same job will open.' :
      'This backup can delay later changes to this site. It runs in the background, even if you sign out.'"
    :close="false" :transition="false"
    :ui="{ content: 'backup-dialog', overlay: 'backup-shade', footer: 'justify-end' }">
    <UButton :disabled="disabled" size="lg" icon="i-lucide-cloud-upload">{{ retry ? 'Retry same request' : 'Back up' }}</UButton>
    <template #body>
      <dl>
        <div><dt>Domain</dt><dd>{{ site.domain }}</dd></div>
        <div><dt>Environment ID</dt><dd class="identifier">{{ site.id }}</dd></div>
        <div><dt>{{ retry ? 'Requested revision' : 'Live revision' }}</dt><dd>r{{ retry?.revision ?? site.revision }}</dd></div>
        <div><dt>Scope</dt><dd>This site only</dd></div>
      </dl>
      <p v-if="retry">A queued backup can delay changes. The live revision is now r{{ site.revision }}.</p>
      <p v-else>If a previous request lost its response, check <code>keelstead backup history</code> before starting another.</p>
    </template>
    <template #footer>
      <UButton variant="outline" color="neutral" @click="open = false">Cancel</UButton>
      <UButton :disabled="disabled" @click="confirm">{{ retry ? 'Retry request' : 'Start backup' }}</UButton>
    </template>
  </UModal>
</template>
