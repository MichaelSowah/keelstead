export function pending(state, work) {
  if (state.busy) return
  state.busy = true
  state.error = ''
  state.done = ''
  setTimeout(() => {
    state.busy = false
    work()
  }, 340)
}
