// What the commands of one deployment did. The output is text and stays text.
import { validID, type Job } from './api.ts'

const states = ['waiting', 'running', 'done', 'skipped', 'command_failed', 'command_timeout', 'command_unknown', 'program_missing']
export interface CommandRow {
  position: number
  migration: boolean
  // It created files before the version started. These have their own numbers.
  fileCommand?: boolean
  text: string
  words: string[]
  state: string
  exitCode?: number
  duration?: number
  output?: string
  outputCut?: boolean
}
export const seconds = (n: number | null | undefined) => n == null ? undefined
  : n < 60 ? n + ' s' : Math.floor(n / 60) + ' min' + (n % 60 ? ' ' + n % 60 + ' s' : '')
const valid = (c: any): c is CommandRow => !!c && Number.isSafeInteger(c.position) && typeof c.text === 'string' && Array.isArray(c.words) &&
  c.words.every((w: unknown) => typeof w === 'string') && states.includes(c.state) && (c.output === undefined || typeof c.output === 'string') &&
  (c.exitCode == null || Number.isSafeInteger(c.exitCode)) && (c.duration == null || Number.isSafeInteger(c.duration) && c.duration >= 0)

export type CommandJob = Partial<Job> & { operation: string; revision?: number; safetyBackup?: string; commands?: unknown }
export function commandResult(job: CommandJob) {
  const rows = job.commands
  if (!Array.isArray(rows) || !rows.length || rows.length > 21 || !rows.every(valid)) return null
  return {
    commands: rows.map(c => ({ ...c, duration: seconds(c.duration) })),
    // Nothing was online before that a failure could have kept.
    creating: job.operation.startsWith('setup') || !job.revision,
    backupID: validID(job.safetyBackup!) ? job.safetyBackup : ''
  }
}
// The deployments that can run the saved commands of a site.
export const runsCommands = ['update', 'setup', 'setup-continue', 'activate', 'stage-activate', 'stage-promote', 'rollback']
