import { selectedProgram } from '../dashboard/programs.js'
import { ciDialog, githubPages } from '../dashboard/ci.js'
import { reactive, toRaw } from 'vue'
import { repositoryName } from '../dashboard/project.js'
import { pending } from './pending.js'

const utc = (offset = 0) => new Date(Date.now() + offset).toISOString()
const publicSample = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIReviewOnly'
// The words of the server beside the switch of a staging copy.
const noBackup =
  'Keelstead makes no backup of a staging copy. If a migration fails halfway, its database stays as it is then.'
function workflow(files, end = '', build) {
  return (
    [
      '# Design review only. No connection is made.',
      'name: Deploy',
      'on: [push]',
      'jobs:',
      '  deploy:',
      ...(build?.python ? ['    runs-on: ubuntu-24.04-arm','    container: python:'+build.python+'-slim'] : build?.version ? ['    runs-on: ubuntu-24.04-arm','    container: node:'+build.version+'-bookworm'] : ['    runs-on: ubuntu-latest']),
      '    steps:',
      '      - uses: actions/checkout@v4',
      ...(build?.go ? [
        '      - uses: actions/setup-go@v5',
        '        with:',
        '          go-version-file: go.mod',
        '      - run: go test ./...',
        '      - run: |',
        '          CGO_ENABLED=0 GOOS=linux GOARCH='+build.arch+' go build -trimpath -o '+build.binary+' '+(build.main.includes(' ') ? "'"+build.main+"'" : build.main),
        '          zip -qr release.zip '+[build.binary,...build.paths.map(p=>"'"+p+"'")].join(' ')+' -x ".git/*" ".env*"'
      ] : build?.python ? [
        '      - uses: astral-sh/setup-uv@v6',
        '      - run: apt-get update && apt-get install -y zip',
        '      - run: |',
        '          if test -f uv.lock; then uv export --frozen --no-dev --no-emit-project -o requirements.txt; fi',
        '          if test -f pylock.toml; then packages=pylock.toml; else packages=requirements.txt; fi',
        '          uv pip install --target python_packages -r "$packages"',
        '          export PYTHONPATH="$PWD/python_packages"',
        '          if test -d python_packages/pytest; then python -m pytest; fi',
        '          zip -qr release.zip . -x ".git/*" ".env*" ".venv/*"'
      ] : build?.output ? [
        '      - run: |',
        '          if test -f package.json && node -e "process.exit(require(\'./package.json\').scripts?.build ? 0 : 1)"; then',
        '            npm ci && npm test --if-present && npm run build',
        '          fi',
        '      - run: cd '+build.output+' && zip -qr "$RUNNER_TEMP/release.zip" . -x ".git/*" ".env*"'
      ] : build ? [
        '      - run: apt-get update && apt-get install -y zip',
        '      - run: |',
        '          corepack enable',
        '          if test -f package-lock.json; then npm ci && npm test && npm run build && npm prune --omit=dev',
        '          elif test -f pnpm-lock.yaml; then pnpm install --frozen-lockfile && pnpm test && pnpm build && pnpm prune --prod',
        '          elif test -f yarn.lock; then yarn install --frozen-lockfile && yarn test && yarn build && yarn install --production',
        '          else echo "A lock file is required"; exit 1; fi',
        '      - run: zip -qr release.zip '+build.paths.join(' ')+' -x ".git/*" ".env" "*/.env" ".npmrc"'
      ] : files
        ? [
            '      - run: composer install --no-interaction',
            '      - run: if test -f package-lock.json; then npm ci && npm run build --if-present; fi',
            '      - run: composer test',
            '      - run: zip -qr release.zip . -x ".git/*" ".env" "node_modules/*"'
          ]
        : ['      - run: docker build -t app .', '      # Test and publish the image, then use its digest.']),
      '      - name: Review deployment',
      '        env:',
      '          HOST: \x24{{ vars.DEPLOY_HOST' + end + ' }}',
      '          PORT: \x24{{ vars.DEPLOY_PORT' + end + ' }}',
      '          KNOWN_HOSTS: \x24{{ secrets.DEPLOY_KNOWN_HOSTS' + end + ' }}',
      '          KEY: \x24{{ secrets.DEPLOY_KEY' + end + ' }}',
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
      siteId: a.id,
      get siteName() {
        return a.name
      },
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
    const goFiles = files && a.type === 1
    const binary = () => selectedProgram(a.project.startCommand, a.project)
    const python = files && a.type===6
    const node = files && a.type===5
    const isStatic = files && a.type===2
    const render=(end='')=>goFiles ? {
      previewWorkflow:(paths,main)=>workflow(true,end,{go:true,main,paths,arch:s.flow.arch,binary:binary().path})
    } : isStatic ? {previewWorkflow:paths=>workflow(true,end,{output:paths[0]})} : node ? {previewWorkflow:paths=>workflow(true,end,{paths,version:a.version})} : {}
    const keys =
      a.id === 101
        ? [key(a, 'github-actions', 'active'), key(a, 'legacy', 'old')]
        : a.id === 102
          ? [key(a, 'preview', 'stopped', 'went_online'), key(a, 'nightly', 'waiting')]
          : []
    ci.keys.push(...keys)
    const repository = () => repositoryName(a.project?.repository || a.repo?.Repository)
    const end = '_' + a.name.replaceAll('-', '__').replaceAll('.', '_').toUpperCase()
    const values = (m, end = '') => {
      const destination = m.port === 22 ? m.host : '[' + m.host + ']:' + m.port
      return [
        { name: 'DEPLOY_HOST' + end, kind: 'variable', value: m.host },
        { name: 'DEPLOY_PORT' + end, kind: 'variable', value: String(m.port) },
        { name: 'DEPLOY_KNOWN_HOSTS' + end, kind: 'secret', value: destination + ' ' + publicSample },
        { name: 'DEPLOY_KEY' + end, kind: 'secret', value: '' }
      ]
    }
    const path = '.github/workflows/keelstead-' + a.name + '.yml'
    a.ci = {
      upgradeCommand: 'keelstead inventory upgrade --to=34 --backup="${ID:?Set the fresh full backup UUID}"',
      get outputFolder(){return isStatic?a.staticConfig.root:undefined},
      get pack(){return node?a.project.pack:null}, ...render(),
      python,
      get mainPackage(){return goFiles ? binary()?.mainPackage || '.' : undefined},
      kind: files ? 'files' : 'image',
      keys,
      host: 'deploy.example.com',
      port: 22,
      localCommand: 'ssh-keygen -t ed25519 -f ~/.ssh/keelstead-ci && cat ~/.ssh/keelstead-ci.pub',
      get locked() {
        return ci.upgrade ? 'Run the upgrade on the server first.' : ''
      },
      get lockCommand() {
        return this.upgradeCommand
      },
      get reason() {
        return ci.upgrade
          ? 'upgrade_needed'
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
        return values(this)
      },
      environment: a.name,
      get repository() {
        return { ...render(end), values: values(this, end), workflow: node || isStatic || goFiles ? '' : workflow(files, end, python ? {python:a.version} : undefined), workflowPath: path }
      },
      get branch() {
        return a.project?.branch || ''
      },
      get settings() {
        return githubPages(repository())
      },
      get workflow(){return node || isStatic || goFiles ? '' : workflow(files,'',python ? {python:a.version} : undefined)},
      workflowPath: path,
      noBackup: a.staging ? noBackup : '',
      runCommands: false,
      lastUse: a.id === 101 ? keys[0].lastUse : ''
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
      const production = key(a, 'production', 'active')
      ci.keys.push(production)
      keys.push(production)
      a.ci.lastUse = utc(-180 * 60000)
      a.ci.runCommands = true
    }
  }
  // Polling replaces the page model. Keep the sample's computed properties intact.
  function refresh(a, patch) {
    const copy = Object.defineProperties({}, Object.getOwnPropertyDescriptors(toRaw(a.ci)))
    a.ci = Object.assign(copy, { keys: ci.keys.filter((k) => k.siteId === a.id) }, patch)
  }
  const ci = reactive({
    keys: [],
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
      if (!a.ci.loaded) {
        const { host, port } = a.ci
        refresh(a, { loading: true, host: '', port: '' })
        setTimeout(() => refresh(a, { loading: false, loaded: true, host, port }), 220)
      }
      history.pushState(null, '', '#/site/' + a.id + '/deployments/ci' + (focus ? '/commands' : ''))
      route()
    },
    setAddress(a, v) {
      Object.assign(a.ci, v)
    },
    // As the live page: true once the key is there.
    create: (a, v, manual = false) => new Promise((answer) => {
      const m = a.ci
      if (m.busy) return answer(false)
      pending(m, () => {
        if (m.keys.some((k) => k.name === v.name)) {
          m.error = 'That name is in use. Choose another key name.'
          return answer(false)
        }
        const k = key(a, v.name, 'waiting')
        k.manual = manual
        Object.defineProperty(k, 'install', {
          enumerable: true,
          get: () => 'keelstead ci install ' + a.name + " --key='" + v.publicKey + "'"
        })
        ci.keys.unshift(k)
        refresh(a, {})
        answer(true)
        if (!ci.delay)
          setTimeout(() => {
            const m = a.ci
            const row = m.keys.find((x) => x.id === k.id)
            if (row?.state === 'waiting') {
              if (m.keys.filter((x) => ['active', 'old'].includes(x.state)).length >= 10) {
                m.error = 'Ten keys are active. Stop one first.'
                return
              }
              ci.keys = ci.keys.map((x) => (x.id === k.id ? { ...x, state: 'active' } : x))
              refresh(a, {})
            }
          }, 5500)
      })
    }),
    discard(a, k) {
      ci.keys = ci.keys.filter((x) => x.siteId !== a.id || x.id !== k.id || x.state !== 'waiting')
      refresh(a, { done: 'Waiting key discarded.' })
    },
    confirm(a, action, k) {
      const spec = ciDialog(action, k, a.ci?.noBackup)
      ci.dialog = {
        ...spec,
        site: a.name,
        send({ password: answer }) {
          const d = ci.dialog
          const valid = !spec.password || !!answer
          pending(d, () => {
            if (!valid || ci.refuse) {
              d.error = 'The request was refused. Check your access and try again.'
              return
            }
            const m = a.ci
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
