// Whether the version online has a program. The review of a command says so,
// and saves nothing. A program is asked for once, after a pause in typing.
import { reactive } from 'vue'
import { quoted } from '../../dashboard/commands.js'

export function programs({ c, still }) {
  const states = {}
  function of(id) {
    if (states[id]) return states[id]
    const missing = reactive({})
    let wanted = '', timer, asking = Promise.resolve(), quiet = 0
    async function ask(program) {
      const flight = new AbortController()
      try {
        const plan = await c.applicationRequest('commands-save', id, flight.signal, { commandSet: { migration: null, commands: [{ text: quoted([program]), limit: 1 }] } })
        // A site from files also names its saved commands for files, and first.
        missing[program] = !!plan.commands?.findLast((x) => !x.fileCommand)?.missing
      } catch { missing[program] = false } // It is only a hint.
    }
    return states[id] = {
      // Components call this while they draw, so the question comes later.
      inspect(program) {
        if (!program || Object.hasOwn(missing, program) || quiet || wanted === program) return !!missing[program]
        clearTimeout(timer)
        wanted = program
        timer = setTimeout(() => {
          wanted = ''
          if (!quiet && still(id)) asking = asking.then(() => ask(program))
        }, 600)
        return false
      },
      learn(lines) { for (const x of lines) if (x?.words?.[0]) missing[x.words[0]] = !!x.missing },
      forget() { for (const key of Object.keys(missing)) delete missing[key] },
      // A session has one open review. A question must not replace the one that
      // the password is about to confirm.
      async hold(work) {
        quiet++
        clearTimeout(timer)
        wanted = ''
        try { await asking; return await work() } finally { quiet-- }
      }
    }
  }
  return { of, clear() { for (const id of Object.keys(states)) delete states[id] } }
}
