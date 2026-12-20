import '../dashboard/styles/ui.css'
import { createApp } from 'vue'
import { addIcon } from '@iconify/vue'
import { init } from 'virtual:nuxt-ui-icons'
import App from './App.vue'
import Routing from '../dashboard/Routing.vue'
import { createModel, Icon, Mark } from '../dashboard/model.js'
import source from './source.js'

init(addIcon)
createApp(App)
  .provide('dashboardModel', () => createModel(source))
  .component('Routing', Routing)
  .component('Icon', Icon)
  .component('Mark', Mark)
  .mount('#app')
