<script setup>
defineProps({ info: Object, connected: Boolean })
defineEmits(['action'])
</script>
<template>
  <div class="taskRow taskHint taskGap">
    <span v-if="info" role="status">
      <template v-if="info.status === 'image_private'"
        >This image is private. Add a credential for {{ info.registry }}.</template
      >
      <template v-else-if="info.status === 'credential_refused'"
        >The saved credential for {{ info.registry }} no longer works.</template
      >
      <template v-else-if="info.status === 'two_factor_required'"
        >Private images need two-factor login.</template
      >
      <template v-else
        >Private image · credential for {{ [info.registry, info.owner].filter(Boolean).join('/') }}</template
      >
    </span>
    <UButton
      variant="link"
      class="link"
      :disabled="!connected"
      :title="!connected ? 'Not connected yet' : undefined"
      @click="
        $emit(
          'action',
          { image_private: 'add', credential_refused: 'replace', two_factor_required: 'enable' }[
            info?.status
          ] || 'registry',
          info?.row
        )
      "
    >
      {{
        {
          image_private: 'Add credential',
          credential_refused: 'Replace credential',
          two_factor_required: 'Turn on'
        }[info?.status] || 'Registry credentials'
      }}
    </UButton>
  </div>
</template>
