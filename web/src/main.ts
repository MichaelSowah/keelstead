import './style.css'
import { addIcon } from '@iconify/vue'
import { init } from 'virtual:nuxt-ui-icons'
import { createApp } from 'vue'
import App from './App.vue'

// The runtime theme installer injects a style element blocked by our CSP.
// Use the Vite component resolver and the generated stylesheet only.
init(addIcon)
createApp(App).mount('#app')
