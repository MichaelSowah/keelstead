// Runs a component without a page: its script, its life and its events. What it
// would draw is tested as text, or in the browser lab.
import { createRenderer, ssrContextKey } from 'vue'

const nothing = () => {}
const { createApp } = createRenderer({ insert: nothing, remove: nothing, createElement: () => ({}), createText: () => ({}), createComment: () => ({}), setText: nothing, setElementText: nothing, patchProp: nothing, parentNode: () => null, nextSibling: () => null })
export function mount(screen, props) {
  const app = createApp({ ...screen, render: () => null, ssrRender: undefined }, props).provide(ssrContextKey, {})
  return { state: app.mount({}).$.setupState, close: () => app.unmount() }
}
