import { readFileSync, readdirSync } from 'node:fs'
import { icons } from '@iconify-json/lucide'
// Runtime names in the dashboard catalog also need to be bundled offline.
const source = ['dashboard', 'review']
  .flatMap((dir) =>
    readdirSync(dir)
      .filter((f) => /\.(js|vue)$/.test(f))
      .map((f) => readFileSync(dir + '/' + f, 'utf8'))
  )
  .join('\n')
export default [...Object.keys(icons.icons), ...Object.keys(icons.aliases || {})]
  .filter((name) => source.includes("'" + name + "'") || source.includes('"' + name + '"'))
  .map((name) => 'i-lucide-' + name)
