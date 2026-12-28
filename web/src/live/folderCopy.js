// What the review of a copy to staging says about one kept folder. The site
// chose the names in it, so they are only text.
import { asText } from '../files'
import { fileMessages } from '../fileMessages'
import { fileSize } from '../../dashboard/project.js'

const unfinished = 'This folder is large, so Keelstead has not looked at all of it yet. You can look again or go on. The copy checks everything once production is stopped. If it finds a problem, it copies nothing and names the file. Then start production again.'
const known = (n) => Number.isSafeInteger(n) && n >= 0

export function folderCopy(copy, path) {
  const facts = [['Folder', path]]
  if (!copy) return { facts, note: '', refusal: '', path: '' }
  const more = copy.unfinished === true ? ' so far' : ''
  facts.push(['Files and folders', known(copy.entries) ? copy.entries.toLocaleString('en') + more : 'Unknown'],
    ['Size', known(copy.bytes) ? fileSize(copy.bytes) + more : 'Unknown'],
    ['Maximum', '20 GiB · 200,000 files and folders · 2 hours'])
  const own = /^writable_/.test(copy.refusal) && Object.hasOwn(fileMessages, copy.refusal)
  return { facts, note: more && !copy.refusal ? unfinished : '',
    refusal: !copy.refusal ? '' : own ? fileMessages[copy.refusal] : 'This folder cannot be copied. Nothing was copied.',
    path: copy.refusal ? asText(copy.path) : '' }
}
