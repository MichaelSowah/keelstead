import { line } from '../dashboard/commands.js'
import { pending } from './pending.js'
export function cache(site) {
  const laravel = site.settings['Build preset'] === 'Laravel'
  return {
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
    save(policy) {
      pending(this, () => {
        this.saved = policy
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
        this.done =
          'Cache purged. ' +
          (this.saved.command.text === 'php artisan cache:clear'
            ? 'INFO  Application cache cleared successfully.'
            : 'Clear command exited with status 0.')
      })
    }
  }
}
