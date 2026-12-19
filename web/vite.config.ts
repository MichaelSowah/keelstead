import vue from '@vitejs/plugin-vue'
import ui from '@nuxt/ui/vite'
import { defineConfig } from 'vite'
import { bundledIcons } from './src/icons.ts'

export default defineConfig(async ({ mode }) => {
  const review = mode === 'review'
  // The approved dashboard on live data, before it replaces the installed console.
  const live = mode === 'live'
  const icons = review || live ? [...bundledIcons, ...(await import('./review/icons.mjs')).default] : bundledIcons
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
    }, live && {
      name: 'keelstead-live-dashboard',
      transformIndexHtml: {
        order: 'pre',
        handler: html => html.replace('/src/main.ts', '/src/live/main.js')
      }
    }],
    build: { assetsInlineLimit: 0, sourcemap: false,
      ...(review && { outDir: '../bin/ui-review/public', emptyOutDir: true }),
      ...(live && { outDir: '../bin/ui-live', emptyOutDir: true }) }
  }
})
