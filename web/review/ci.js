import { reactive } from 'vue'
import { repositoryName } from '../dashboard/project.js'
import { pending } from './pending.js'

const utc = (offset = 0) =>
  new Date(Date.now() + offset).toISOString().slice(0, 16).replace('T', ' ') + ' UTC'
const publicSample = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIReviewOnly'
function workflow(files) {
  return (
    [
      '# Design review only. No connection is made.',
      'name: Deploy',
      'on: [push]',
      'jobs:',
      '  deploy:',
      '    runs-on: ubuntu-latest',
      '    steps:',
      '      - uses: actions/checkout@v4',
      ...(files
        ? [
            '      - run: composer install --no-interaction',
            '      - run: if test -f package-lock.json; then npm ci && npm run build --if-present; fi',
            '      - run: composer test',
            '      - run: zip -qr release.zip . -x ".git/*" ".env" "node_modules/*"'
          ]
        : ['      - run: docker build -t app .', '      # Test and publish the image, then use its digest.']),
      '      - name: Review deployment',
      '        env:',
      '          HOST: \x24{{ vars.DEPLOY_HOST }}',
      '          PORT: \x24{{ vars.DEPLOY_PORT }}',
      '          KNOWN_HOSTS: \x24{{ vars.DEPLOY_KNOWN_HOSTS }}',
      '          KEY: \x24{{ secrets.DEPLOY_KEY }}',
      '        run: echo "Preview only · ' +
        (files ? 'deploy-files REVISION COMMIT SIZE SHA256' : 'deploy REVISION IMAGE') +
        '"'
    ].join('\n') + '\n'
  )
}

export function reviewCi(s, route) {
  let sequence = 0
  const key = (a, name, state, reason = '') => {
    const id = 'key-' + ++sequence
    return {
      id,
      name,
      state,
      legacy: state === 'old',
      reason,
      fingerprint: 'SHA256:ReviewExampleOnly' + sequence,
      endsAt: utc(86400000),
      lastUse: state === 'waiting' ? '' : utc(-840000),
      get remove() {
        return 'keelstead ci remove ' + a.name + ' --id=' + id
      }
    }
  }
  function prepare(a) {
    if (a.ci) return
    const files = !!a.project
    const keys =
      a.id === 101
        ? [key(a, 'github-actions', 'active'), key(a, 'legacy', 'old')]
        : a.id === 102
          ? [key(a, 'preview', 'stopped', 'went_online'), key(a, 'nightly', 'waiting')]
          : []
    const repository = () => repositoryName(a.project?.repository || a.repo?.Repository)
    a.ci = {
      upgradeCommand: 'keelstead inventory upgrade --to=34 --backup="${ID:?Set the fresh full backup UUID}"',
      kind: files ? 'files' : 'image',
      keys,
      host: 'deploy.example.com',
      port: 22,
      localCommand: 'ssh-keygen -t ed25519 -f ~/.ssh/keelstead-ci && cat ~/.ssh/keelstead-ci.pub',
      get reason() {
        return ci.upgrade
          ? 'upgrade_needed'
          : a.type === 2
            ? 'static'
            : a.type === 4
              ? 'proxy'
              : a.stopped
                ? 'site_stopped'
                : ''
      },
      get manual() {
        return ci.manual
      },
      get values() {
        const destination = this.port === 22 ? this.host : '[' + this.host + ']:' + this.port
        return [
          { name: 'DEPLOY_HOST', kind: 'Variable', value: this.host },
          { name: 'DEPLOY_PORT', kind: 'Variable', value: String(this.port) },
          { name: 'DEPLOY_KNOWN_HOSTS', kind: 'Variable', value: destination + ' ' + publicSample },
          { name: 'DEPLOY_KEY', kind: 'Secret' }
        ]
      },
      get settingsURL() {
        const repo = repository()
        return /^[\w.-]+\/[\w.-]+$/.test(repo)
          ? 'https://github.com/' + repo + '/settings/secrets/actions'
          : ''
      },
      workflow: workflow(files),
      workflowPath: '.github/workflows/deploy.yml',
      runCommands: false,
      lastUse: a.id === 101 ? keys[0].lastUse + ' · ' + keys[0].name : ''
    }
    if (a.id === 101) {
      const result = {
        keyName: 'github-actions',
        commit: a.releases[0].commit.shortId,
        ci_skipped_commands: true
      }
      a.releases[0].ci = result
      a.lastCommands = result
      const job = s.jobs.find((j) => j.ci_skipped_commands)
      if (job) Object.assign(job, { commandResult: result, source: 'CI' })
    }
    if (a.id === 102) {
      a.lastCommands = { keyName: 'preview', reason: 'needs_operator' }
      a.failedMigration = 'Add shipment tracking · r18'
    }
    if (a.id === 104) {
      a.lastCommands = a.releases[0].ci = {
        keyName: 'production',
        commands: [{ text: 'bin/warm-cache', state: 'done', duration: '2 s', exitCode: 0 }]
      }
      a.ci.keys.push(key(a, 'production', 'active'))
      a.ci.lastUse = utc(-180 * 60000) + ' · production'
      a.ci.runCommands = true
    }
  }
  const ci = reactive({
    prepare,
    generate() {
      const token = crypto.randomUUID()
      return {
        privateKey:
          '-----BEGIN OPENSSH PRIVATE KEY-----\nDEMO ONLY · ' + token + '\n-----END OPENSSH PRIVATE KEY-----',
        publicKey: publicSample + token.replaceAll('-', '')
      }
    },
    open(a, focus = false) {
      history.pushState(null, '', '#/site/' + a.id + '/deployments/ci' + (focus ? '/commands' : ''))
      route()
    },
    setAddress(a, v) {
      Object.assign(a.ci, v)
    },
    create(a, v, manual = false) {
      const m = a.ci
      pending(m, () => {
        if (m.keys.some((k) => k.name === v.name)) {
          m.error = 'That name is in use. Choose another key name.'
          return
        }
        const k = key(a, v.name, 'waiting')
        k.manual = manual
        Object.defineProperty(k, 'install', {
          enumerable: true,
          get: () => 'keelstead ci install ' + a.name + " --key='" + v.publicKey + "'"
        })
        m.keys.unshift(k)
        m.created = k.id
        if (!ci.delay)
          setTimeout(() => {
            const row = m.keys.find((x) => x.id === k.id)
            if (row?.state === 'waiting') {
              if (m.keys.filter((x) => ['active', 'old'].includes(x.state)).length >= 10) {
                m.error = 'Ten keys are active. Stop one first.'
                return
              }
              row.state = 'active'
            }
          }, 5500)
      })
    },
    discard(a, k) {
      a.ci.keys = a.ci.keys.filter((x) => x.id !== k.id || x.state !== 'waiting')
      a.ci.done = 'Waiting key discarded.'
    },
    confirm(a, action, k) {
      const m = a.ci
      const [title, submit, text, password] = {
        stop: [
          'Stop ' + k?.name + '?',
          'Stop key',
          'This key will no longer deploy to this site. You can allow it again.',
          false
        ],
        allow: [
          'Allow ' + k?.name + ' again?',
          'Allow key',
          k?.reason === 'went_online'
            ? 'A push now reaches every visitor.'
            : 'This key can deploy to the site again.',
          true
        ],
        enable: [
          'Let CI run saved commands?',
          'Turn on',
          'A push can then change your database without you. This includes commands saved now and later. Keelstead makes a backup before each push that runs data commands, which uses disk space.',
          true
        ],
        disable: [
          'Stop running data commands?',
          'Turn off',
          'CI will skip migrations and saved data commands. File commands still run.',
          false
        ]
      }[action]
      ci.dialog = {
        title,
        submit,
        text,
        password,
        site: a.name,
        send({ password: answer }) {
          const d = ci.dialog
          const valid = !password || !!answer
          pending(d, () => {
            if (!valid || ci.refuse) {
              d.error = 'The request was refused. Check your access and try again.'
              return
            }
            if (k) {
              const row = m.keys.find((x) => x.id === k.id)
              if (
                action === 'allow' &&
                m.keys.filter((x) => ['active', 'old'].includes(x.state)).length >= 10
              ) {
                d.error = 'Ten keys are active. Stop one first.'
                return
              }
              row.state = action === 'stop' ? 'stopped' : row.legacy ? 'old' : 'active'
              row.reason = ''
              d.done = k.name + (action === 'stop' ? ' stopped.' : ' allowed again.')
            } else {
              m.runCommands = action === 'enable'
              d.done = m.runCommands ? 'CI can run saved commands.' : 'CI will skip saved data commands.'
            }
          })
        }
      }
    }
  })
  for (const a of s.sites) prepare(a)
  return ci
}
