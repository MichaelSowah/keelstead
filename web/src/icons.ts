// Values selected at runtime must also enter the offline Vite bundle.
export const siteIcons = {
  php: 'i-lucide-layers', go: 'i-lucide-code-xml', node: 'i-lucide-hexagon', docker: 'i-lucide-box',
  static: 'i-lucide-file-code', proxy: 'i-lucide-network'
}
export const stateIcons = {
  active: 'i-lucide-circle-check', stopped: 'i-lucide-circle-stop',
  unknown: 'i-lucide-circle-question-mark', attention: 'i-lucide-triangle-exclamation-point',
  waiting: 'i-lucide-clock', running: 'i-lucide-loader-circle',
  failed: 'i-lucide-circle-x', cancelled: 'i-lucide-ban'
}
export const jobIcons = { backup: 'i-lucide-archive', other: 'i-lucide-list-checks' }
export const sectionIcons = { activity: 'i-lucide-activity' }
// Icons passed as props to Nuxt UI controls, and the ones Nuxt UI draws itself
// (pager arrows, close, search, external link).
export const controlIcons = ['i-lucide-list-filter', 'i-lucide-arrow-down-up', 'i-lucide-chevron-down', 'i-lucide-check',
  'i-lucide-chevron-left', 'i-lucide-chevron-right', 'i-lucide-chevrons-left', 'i-lucide-chevrons-right', 'i-lucide-ellipsis',
  'i-lucide-x', 'i-lucide-scroll-text', 'i-lucide-rotate-ccw-clock', 'i-lucide-settings', 'i-lucide-search', 'i-lucide-arrow-up-right', 'i-lucide-loader-circle']
export const bundledIcons = [...Object.values(siteIcons), ...Object.values(stateIcons), ...Object.values(jobIcons), ...Object.values(sectionIcons), ...controlIcons]
