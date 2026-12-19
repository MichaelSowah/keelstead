import { readFileSync, readdirSync } from 'node:fs'
import { icons } from '@iconify-json/lucide'
// Icon names written as strings in these folders are chosen at runtime, so the
// offline bundle must include them.
export default function scan(dirs) {
  const source = dirs
    .flatMap((dir) =>
      readdirSync(dir)
        .filter((f) => /\.(js|vue)$/.test(f))
        .map((f) => readFileSync(dir + '/' + f, 'utf8'))
    )
    .join('\n')
  return [...Object.keys(icons.icons), ...Object.keys(icons.aliases || {})]
    .filter((name) => source.includes("'" + name + "'") || source.includes('"' + name + '"'))
    .map((name) => 'i-lucide-' + name)
}
