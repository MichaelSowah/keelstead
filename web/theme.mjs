import colors from 'tailwindcss/colors'
import { writeFileSync } from 'node:fs'

const palette = {
  primary: 'blue', secondary: 'indigo', success: 'blue', info: 'sky',
  warning: 'amber', error: 'red', neutral: 'slate'
}
const lines = ['@layer theme { :root {']
for (const [key, name] of Object.entries(palette)) {
  for (const [shade, value] of Object.entries(colors[name])) {
    lines.push(`  --ui-color-${key}-${shade}: ${value};`)
  }
  if (key !== 'neutral') lines.push(`  --ui-${key}: var(--ui-color-${key}-700);`)
}
writeFileSync('src/theme.css', lines.join('\n') + '\n}}\n')
