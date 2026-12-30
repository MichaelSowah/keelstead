import { line } from '../dashboard/commands.js'
import { pending } from './pending.js'
export function cache(site) {
  const laravel = site.settings['Build preset'] === 'Laravel'
  return {
    known: null,
    container: !!site.container,
    staging: !!site.staging,
    saved: {
      engine: 'Disabled',
      lifetime: 'Off',
      excluded: [],
      command: line(laravel ? 'php artisan cache:clear' : '')
    },
    reset() {
      this.done = this.error = this.output = ''
    },
    save({ password, ...policy }) {
      pending(this, () => {
        if (password === 'wrong') {
          this.error = 'Check the operator password.'
          return
        }
        this.saved = policy
        this.known = { ...policy.command }
        this.done = 'Cache policy saved.'
      })
    },
    purge() {
      pending(this, () => {
        if (this.saved.command.text.startsWith('fail')) {
          this.output = 'Clear command exited with status 1.'
          this.error = 'Could not clear the application cache.'
          return
        }
        this.done = 'Cache purged.'
        this.output = (this.saved.command.text === 'php artisan cache:clear'
            ? 'INFO  Application cache cleared successfully.'
            : 'Clear command exited with status 0.')
      })
    }
  }
}
