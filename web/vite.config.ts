import vue from '@vitejs/plugin-vue'
import ui from '@nuxt/ui/vite'
import { defineConfig } from 'vite'

import { bundledIcons } from './src/icons.ts'

export default defineConfig({
  plugins: [vue(), ui({
    colorMode: false,
    icon: { clientBundle: { scan: true, icons: bundledIcons } }
  })],
  build: { assetsInlineLimit: 0, sourcemap: false }
})
