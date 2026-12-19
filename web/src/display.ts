import { ref, watch } from 'vue'

// Only non-sensitive presentation settings may outlive a session.
function preference<T extends string>(key: string, choices: readonly T[]) {
  const value = ref<T>(choices[0])
  try {
    const saved = localStorage.getItem(key)
    value.value = choices.find(choice => choice === saved) ?? choices[0]
  } catch { /* use the default when storage is blocked */ }
  watch(value, choice => {
    try { localStorage.setItem(key, choice) } catch { /* keep the in-memory selection */ }
  })
  return value
}

export const modes = ['System', 'Light', 'Dark'] as const
export const mode = preference('keelstead.appearance', modes)
export const layout = preference('keelstead.layout', ['Grid', 'List'] as const)
const system = matchMedia('(prefers-color-scheme: dark)')
function updateTheme() {
  document.documentElement.classList.toggle('dark', mode.value === 'Dark' || (mode.value === 'System' && system.matches))
}
watch(mode, updateTheme, { immediate: true })
system.addEventListener('change', updateTheme)
