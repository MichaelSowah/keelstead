import { inject, provide } from 'vue'
const dashboard = Symbol('dashboard')
export function provideDashboard() {
  const model = inject('dashboardModel')()
  provide(dashboard, model)
  return model
}
export function useDashboard() {
  return inject(dashboard)
}
