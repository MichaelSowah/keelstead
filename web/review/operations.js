import {dockerSettings} from './docker.js'
// These simulations only change the in-memory review. Drop secrets before any delay.
import {schedules} from './schedules.js'
import {cache} from './cache.js'
import {siteLogs} from './logs.js'
import {sftp} from './sftp.js'
import {trafficRules} from './trafficRules.js'
import {traffic,networks} from './traffic.js'
import {initProject} from './projects.js'
import { savedCommands } from './commands.js'
import { cronJobs, workerGroups } from './processes.js'
import { routes } from './routes.js'
import { reactive } from 'vue'
const date = (days) => new Date(Date.now() + days * 86400000).toISOString().slice(0, 10)
const fingerprint = Array(32).fill('AB').join(':')
function automatic(name, main = false, mode = 'redirect', dns = 'ready') {
  const wait = name.startsWith('waiting.')
  return {
    name,
    main,
    mode,
    dns,
    source: 'automatic',
    issuer: wait ? '' : "Let's Encrypt",
    expiresAt: wait ? '' : date(74),
    status: wait ? 'waiting' : 'issued',
    fingerprint: wait ? '' : fingerprint
  }
}
import { pending } from './pending.js'
export function domains(a, s, exists) {
  const d = reactive({
    rows: a.domains.map(({ Domain }, i) => automatic(Domain, !i, i === 2 ? 'serve' : 'redirect')),
    wordpress:!!a.wp,
    changesURL: a.php && !a.vars.some((v) => v.name === 'APP_URL' && !v.hidden),
    dns: {},
    close() {
      d.error = ''
      d.done = ''
      d.review = null
    },
    lookup(names) {
      for (const n of names)
        d.dns[n] = n.startsWith('missing.') ? 'missing' : n.startsWith('proxy.') ? 'other' : 'ready'
    },
    action(kind, { names, mode, password, planDigest, key, certificate, chain }) {
      const wrong = password === 'wrong'
      if (kind === 'check') {
        const refusal = [key, certificate, chain].find((x) =>
          [
            'key_mismatch',
            'expired',
            'key_protected',
            'chain_broken',
            'covers_other_site',
            'not_covered'
          ].includes(x)
        )
        const missing = refusal === 'not_covered' ? [names[0]] : []
        const trusted = certificate !== 'origin'
        return pending(d, () => {
          if (refusal && !missing.length) {
            d.error = refusal
            return
          }
          d.review = {
            issuer: trusted ? 'Review CA' : 'Cloudflare Origin CA',
            validFrom: date(-20),
            expiresAt: date(14),
            fingerprint,
            covered: names.filter((n) => !missing.includes(n)),
            missing,
            trusted,
            planDigest: crypto.randomUUID()
          }
          if (missing.length) d.error = 'The certificate does not cover ' + missing[0] + '.'
        })
      }
      pending(d, () => {
        const row = d.rows.find((r) => r.name === names[0])
        if (wrong) {
          d.error = 'The password is not correct.'
          return
        }
        if (kind === 'add') {
          if (names.some(exists)) {
            d.error = 'domain_taken'
            return
          }
          d.rows.push(...names.map((n) => automatic(n, false, mode, d.dns[n])))
        }
        if (kind === 'edit') row.mode = mode
        if (kind === 'remove') d.rows = d.rows.filter((r) => r !== row)
        if (kind === 'main') {
          if (row.status === 'waiting') {
            d.error = 'certificate_waiting'
            return
          }
          Object.assign(
            d.rows.find((r) => r.main),
            { main: false, mode: 'redirect' }
          )
          if(a.wp)a.ops.wordpress?.backup()
          row.main = true
          for (const schedule of s.schedules) if (schedule.Scope === a.name) schedule.Scope = row.name
          a.name = row.name
          for(const key of a.ci?.keys||[])if(key.state==='old')key.state='stopped'
          if (a.stage) a.stage.baseline = -1
          d.rows.sort((x, y) => Number(y.main) - Number(x.main))
        }
        if (kind === 'install') {
          if (planDigest !== d.review?.planDigest || d.review.missing.length) {
            d.error = 'Check the certificate again.'
            return
          }
          const { issuer, expiresAt, fingerprint } = d.review
          for (const item of d.rows)
            if (names.includes(item.name))
              Object.assign(item, {
                source: 'imported',
                status: 'renew_by_hand',
                issuer,
                expiresAt,
                fingerprint
              })
        }
        if (kind === 'automatic') Object.assign(row, automatic(row.name, row.main, row.mode, row.dns))
        a.domains = d.rows.map((r) => ({
          Domain: r.name,
          Issuer: r.issuer,
          Expires: r.expiresAt,
          Status: r.status === 'issued' ? 'Issued' : 'Expiring soon'
        }))
        d.done = {
          add: 'Domains added.',
          edit: 'Domain saved.',
          remove: 'Domain removed.',
          main: 'The site restarted on ' + a.name + '.',
          automatic: 'Automatic HTTPS is on.',
          install: 'Certificate installed.'
        }[kind]
      })
    }
  })
  return d
}
export function setupOperations(a, s, exists) {
  a.ops ??= {
    routing: routes(a),
    ...(a.container ? { commands: savedCommands(a), cron: cronJobs(a), worker: workerGroups(a) } : {})
  }
  if(a.type===3 && !a.ops.docker) {
    a.ops.docker=a.docker || dockerSettings(a)
    if(a.releases.length)a.releases[0].image=a.settings.Source
  }
  a.ops.domains ??= domains(a, s, exists)
  s.cloudflare ??= networks()
  a.ops.traffic ??= traffic(a)
  s.schedule ??= schedules(s)
  a.ops.schedule ??= schedules(s,a)
  a.ops.cache ??= cache(a)
  a.ops.logs ??= siteLogs(a)
  if(a.type!==2||!a.staging)a.ops.sftp ??= sftp(a,s)
  a.ops.trafficRules ??= trafficRules(a)
  initProject(a,s)
}
