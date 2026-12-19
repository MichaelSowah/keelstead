import vue from '@vitejs/plugin-vue'
import ui from '@nuxt/ui/vite'
import { defineConfig } from 'vite'
import { bundledIcons } from './src/icons.ts'

export default defineConfig(async ({ mode }) => {
  const review = mode === 'review'
  const icons = review ? [...bundledIcons, ...(await import('./review/icons.mjs')).default] : bundledIcons
  return {
    plugins: [vue(), ui({
      colorMode: false,
      icon: { clientBundle: { scan: true, icons } }
    }), review && {
      name: 'keelstead-design-review',
      transformIndexHtml: {
        order: 'pre',
        handler: html => html.replace('/src/main.ts', '/review/main.js')
      }
    }],
    build: { assetsInlineLimit: 0, sourcemap: false,
      ...(review && { outDir: '../bin/ui-review/public', emptyOutDir: true }) }
  }
})
