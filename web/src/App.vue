<script setup lang="ts">
import mark from './mark.svg'

const revision = import.meta.env.VITE_REVISION
const source = import.meta.env.VITE_SOURCE
</script>

<template>
  <UApp :toaster="null">
    <header>
      <img :src="mark" alt="" width="36" height="36">
      <strong>Keelstead</strong>
    </header>
    <main>
      <p class="eyebrow">Operator console</p>
      <h1>Dashboard preview</h1>
      <p>This build serves the dashboard shell. Sign-in and site controls are still in development.</p>
      <p>Use the Keelstead CLI to manage this server.</p>
    </main>
    <footer>
      <span>Keelstead</span>
      <a v-if="revision && source" :href="source" rel="noreferrer">Source · {{ revision.slice(0, 12) }}</a>
    </footer>
  </UApp>
</template>
