import './style.css'
import { createApp } from 'vue'
import App from './App.vue'

// The runtime theme installer injects a style element blocked by our CSP.
// Use the Vite component resolver and the generated stylesheet only.
createApp(App).mount('#app')
