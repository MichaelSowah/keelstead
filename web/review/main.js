import '../dashboard/styles/ui.css'
import { createApp } from 'vue'
import { addIcon } from '@iconify/vue'
import { init } from 'virtual:nuxt-ui-icons'
import App from './App.vue'
import Routing from '../dashboard/Routing.vue'
import model, { Icon, Mark } from './model.js'

init(addIcon)
createApp(App)
  .provide('dashboardModel', model)
  .component('Routing', Routing)
  .component('Icon', Icon)
  .component('Mark', Mark)
  .mount('#app')
