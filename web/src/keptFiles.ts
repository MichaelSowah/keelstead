// What a backup did not save of the kept folders, and what changed while it was
// saved. A site chooses the names of its files, so they are only text.
import type { RecoveryPoint } from './api'
import { asText } from './files'

export interface KeptLine { text: string; files: { path: string; text: string }[]; more: string }
const files = (n: number) => n.toLocaleString('en') + (n === 1 ? ' file' : ' files')

// The folders of a retired site that a removal would take too.
export const keptFolders = ({ kept = [] }: { kept?: string[] }) =>
  kept.length ? ' Kept folders with data: ' + kept.map(path => asText(path)).join(', ') + '.' : ''

export function keptLines({ kept = [], keptMore = 0 }: Pick<RecoveryPoint, 'kept' | 'keptMore'>, server = false): KeptLine[] {
  const line = (saved: boolean, end: (n: number) => string) => {
    const total = kept.reduce((n, k) => n + (saved ? k.changed : k.notSaved), 0)
    const named = kept.flatMap(k => k.files.filter(f => f.saved === saved)
      .map(f => ({ path: asText((server ? k.site + ' · ' : '') + k.folder + '/' + f.path), text: asText(f.text, 200) })))
    // Folders that are not listed count in neither line.
    const more = [total > named.length ? files(total - named.length) + ' more' : '', keptMore ? keptMore + (keptMore === 1 ? ' more folder is' : ' more folders are') + ' not listed' : '']
    return total ? [{ text: files(total) + end(total), files: named, more: more.filter(Boolean).join(' · ') }] : []
  }
  return [...line(false, n => n === 1 ? ' was not saved' : ' were not saved'), ...line(true, n => n === 1 ? ' changed while it was saved' : ' changed while they were saved')]
}

// What stays of a retired site. The clean-up later removes some files of a site
// from files, so that is also said while nobody knows which kind it is.
export const retireText = (source?: { project?: unknown; loading?: boolean; unread?: boolean }) =>
  'Traffic will stop for this domain. The name can be reused. ' + (source?.project || source?.loading || source?.unread
    ? 'The online version, kept folders, databases, history and backups remain. Earlier versions, and checked files that were never deployed, are removed later. '
    : 'Files, databases, history and backups remain. ') + 'External services keep running.'
