// Inline forms do not get the initial focus provided by a dialog.
function focus(form, { value, oldValue }) {
  if (value === false || oldValue === true) return
  const field = form.querySelector(
    'input:enabled:not([type=hidden]), textarea:enabled, select:enabled, [role=checkbox]:enabled'
  )
  ;(field || form.querySelector('button:enabled'))?.focus()
}
export const vFocusFirst = {
  mounted: focus,
  updated(el, binding) {
    if (binding.value && !binding.oldValue) focus(el, binding)
  }
}
