import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const css = readFileSync(new URL('../dashboard/styles/refined.css', import.meta.url), 'utf8')
const block = (selector) => {
  const from = css.indexOf(selector + ' {')
  assert(from >= 0, selector)
  return Object.fromEntries([...css.slice(from, css.indexOf('}', from)).matchAll(/(--[\w-]+):\s*([^;]+);/g)].map(([, name, value]) => [name, value]))
}
const light = block('html,\n.root.refined')
const dark = block('html.night,\n.root.refined.dark')
const color = (name, theme) => {
  const value = theme[name]
  return value.startsWith('var(') ? color(value.slice(4, -1), theme) : value
}
const brightness = (hex) => {
  const [r, g, b] = [1, 3, 5].map((i) => parseInt((hex.length === 4 ? hex.replace(/\w/g, '$&$&') : hex).slice(i, i + 2), 16) / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4))
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}
const contrast = (a, b, theme = dark) => {
  const [low, high] = [brightness(color(a, theme)), brightness(color(b, theme))].sort((x, y) => x - y)
  return (high + 0.05) / (low + 0.05)
}

test('dark mode has its own value for every colour of light mode', () => {
  // White on --action reads the same in both.
  const missing = Object.keys(light).filter((name) => /^#/.test(light[name]) && name !== '--action' && !dark[name])
  assert.deepEqual(missing, [])
})

test('text, fields and Nuxt UI windows stay readable in dark mode', () => {
  for (const back of ['--bg', '--paper', '--hover', '--ui-bg', '--ui-bg-elevated']) {
    for (const name of ['--ink', '--nav', '--sub', '--blue', '--green', '--alert', '--red', '--ui-text', '--ui-text-dimmed', '--ui-text-muted', '--ui-text-toned', '--ui-text-highlighted', '--ui-primary', '--ui-error'])
      assert(contrast(name, back) >= 4.5, name + ' on ' + back)
    for (const name of ['--field', '--ui-border-accented']) assert(contrast(name, back) >= 3, name + ' on ' + back)
  }
  for (const back of ['--bg', '--code-line', '--code-pick', '--amber'])
    for (const name of ['key', 'text', 'note', 'name', 'call', 'value']) for (const theme of [light, dark])
      assert(contrast('--code-' + name, back, theme) >= 4.5, [theme === dark ? 'dark' : 'light', name, back, contrast('--code-' + name, back, theme)].join(' '))
  assert(contrast('--ui-text-inverted', '--ui-primary') >= 4.5)
})
