import { reactive } from 'vue'
import { line, laravelMigration, list } from '../dashboard/commands.js'
import { pending } from './pending.js'
export const inspect = (program) => ['composer', 'missing'].includes(program)
export function savedCommands(a) {
  const laravel = a.settings['Build preset'] === 'Laravel' && a.db.length
  const state = reactive({
    set: 1,
    approved: a.id !== 105,
    inspect,
    migration: laravel ? line(laravelMigration, 15) : null,
    commands: a.id === 101 ? [line('php artisan event:list')] : a.id === 105 ? [line('php bin/setup')] : [],
    ...a.initialCommands,
    edit() {
      state.done = ''
      state.error = ''
    },
    save({ password, commands, migration, set }) {
      const wrong = password === 'wrong'
      pending(state, () => {
        if (wrong) {
          state.error = 'The password is not correct.'
          return
        }
        if (set !== state.set) {
          state.error = 'The command set changed. Review it again.'
          return
        }
        Object.assign(state, {
          migration,
          commands,
          approved: true,
          set: set + 1,
          done: 'Commands saved. Nothing ran.'
        })
      })
    }
  })
  return state
}
export function execution(set) {
  let n = 0
  return list(set).map((cmd) => ({ ...cmd, position: cmd.migration ? null : ++n, include: true }))
}
export function commandSteps(steps, commands) {
  for (const cmd of commands) {
    cmd.state = cmd.include ? 'waiting' : 'skipped'
    if (cmd.include) {
      cmd.index = steps.length
      steps.push([
        cmd.migration ? 'Running database migrations' : 'Running command ' + cmd.position,
        cmd.text
      ])
    }
  }
  if (commands.some((c) => c.include)) steps.push(['Checking the site again', 'After commands'])
}
export function runCommand(r) {
  const cmds = r.commands || []
  const cmd = cmds.find((c) => c.include && c.index === r.step)
  if (!cmd) return
  let failure = ''
  if (cmd.migration && r.scenario === 'migration') failure = 'command_failed'
  if (cmd.migration && r.scenario === 'unknown') failure = 'command_unknown'
  if (!cmd.migration && cmd.position === Math.min(2, cmds.filter((c) => !c.migration).length)) {
    if (r.scenario === 'timeout') failure = 'command_timeout'
    if (r.scenario === 'command') failure = 'command_failed'
  }
  if (cmd.words[0] === 'false') failure = 'command_failed'
  if (cmd.migration) r.a.retryMigration = !!failure
  Object.assign(cmd, {
    state: failure || 'done',
    duration: failure === 'command_timeout' ? cmd.limit + ' min' : '0.6 s',
    exitCode: failure ? (failure === 'command_failed' ? 1 : null) : 0,
    output: failure ? 'Sample run stopped. Check the application logs.' : 'Completed.\nNo errors.'
  })
  if (failure) {
    for (const next of cmds) if (next.state === 'waiting') next.state = 'skipped'
    return r.scenario === 'migration' ? 'migration' : 'commands'
  }
}
