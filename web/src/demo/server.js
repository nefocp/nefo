// The demo's fake panel API. GET answers come from fixtures recorded from a
// seeded test panel (web/scripts/demo/record.mjs); POST, PUT and DELETE
// answer a plausible success and change the in-memory data where that is
// cheap, so the pages react. Everything is lost on reload. What would need a
// real server answers the "demo_unavailable" error.

const UNAVAILABLE = 'demo_unavailable'

let G = {} // path -> body of a 200 answer (changed by actions)
let other = {} // path -> { status, body } of other recorded answers
let joblogs = {}
let routes = [] // [method, RegExp, kind, jobKind, names]
let shift = 0 // seconds since the recording
let recYear = 2026 // the year of the recording (syslog dates have none)
const S = { signedIn: true, seq: 9000, jobs: [] }

export const ready = Promise.all([import('./data/fixtures.json'), import('./data/routes.json')]).then(([f, r]) => {
  const data = f.default
  shift = Math.round((Date.now() - Date.parse(data.meta.recorded_at)) / 60000) * 60
  recYear = new Date(data.meta.recorded_at).getUTCFullYear()
  for (const [p, rec] of Object.entries(data.get)) {
    const body = moveTimes(rec.body)
    if (rec.status === 200) G[p] = body
    else other[p] = { status: rec.status, body }
  }
  joblogs = data.joblogs || {}
  routes = r.default.map(([method, pattern, kind, jobKind]) => {
    const names = []
    const re = new RegExp('^' + pattern.replace(/[.]/g, '\\.').replace(/\{(\w+)\}/g, (_, n) => (names.push(n), '([^/]+)')) + '$')
    return [method, re, kind, jobKind || '', names]
  })
})

// ---- time: the recording's moments move to now ----

const ISO = /^(\d{4})-(\d\d)-(\d\d)T(\d\d):(\d\d):(\d\d)(\.\d+)?(Z|[+-]\d\d:\d\d)$/
const RECORDED = [1.7e9, 2.1e9] // unix seconds of the years around the recording
function moveTimes(v, key = '') {
  if (typeof v === 'string') {
    if (ISO.test(v)) {
      const t = Date.parse(v)
      if (!Number.isNaN(t)) return new Date(t + shift * 1000).toISOString().replace('.000Z', 'Z')
    }
    return v.length > 24 && shift ? moveLogTimes(v) : v
  }
  // numbers: unix times only (a catalog's version 2026120601 is none)
  if (typeof v === 'number' && !/version|size|bytes|count|total|_id$|^id$|serial/i.test(key)) {
    if (Number.isInteger(v) && v > RECORDED[0] && v < RECORDED[1]) return v + shift
    if (Number.isInteger(v) && v > RECORDED[0] * 1000 && v < RECORDED[1] * 1000) return v + shift * 1000
    return v
  }
  if (Array.isArray(v)) return v.map((x) => moveTimes(x, key))
  if (v && typeof v === 'object') {
    const o = {}
    for (const [k, x] of Object.entries(v)) o[k] = moveTimes(x, k)
    return o
  }
  return v
}

// The dates inside log lines: nginx's "05/Dec/2026:19:36:18", PHP's
// "05-Dec-2026 19:36:18", "2026-12-05 19:36:18" and "2026-12-05T19:36:18",
// and syslog's "Dec  5 19:36:18". The clock time is moved as if it were UTC,
// which moves it by the same amount whatever its zone.
const MON = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
const p2 = (n) => String(n).padStart(2, '0')
const LOG_DATES = [
  [/\b(\d\d)([/-])(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\2(\d{4})([: ])(\d\d):(\d\d):(\d\d)/g, (m, d, sep, mon, y, sep2, h, mi, s) => {
    const t = moved(Date.UTC(+y, MON.indexOf(mon), +d, +h, +mi, +s))
    return `${p2(t.getUTCDate())}${sep}${MON[t.getUTCMonth()]}${sep}${t.getUTCFullYear()}${sep2}${p2(t.getUTCHours())}:${p2(t.getUTCMinutes())}:${p2(t.getUTCSeconds())}`
  }],
  [/\b(\d{4})-(\d\d)-(\d\d)([ T])(\d\d):(\d\d):(\d\d)/g, (m, y, mo, d, sep, h, mi, s) => {
    const t = moved(Date.UTC(+y, +mo - 1, +d, +h, +mi, +s))
    return `${t.getUTCFullYear()}-${p2(t.getUTCMonth() + 1)}-${p2(t.getUTCDate())}${sep}${p2(t.getUTCHours())}:${p2(t.getUTCMinutes())}:${p2(t.getUTCSeconds())}`
  }],
  [/\b(\d\d) (Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) (\d{4}) (\d\d):(\d\d):(\d\d)/g, (m, d, mon, y, h, mi, s) => {
    const t = moved(Date.UTC(+y, MON.indexOf(mon), +d, +h, +mi, +s))
    return `${p2(t.getUTCDate())} ${MON[t.getUTCMonth()]} ${t.getUTCFullYear()} ${p2(t.getUTCHours())}:${p2(t.getUTCMinutes())}:${p2(t.getUTCSeconds())}`
  }],
  [/(^|\n)(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) ([ \d]\d) (\d\d):(\d\d):(\d\d)/g, (m, start, mon, d, h, mi, s) => {
    const t = moved(Date.UTC(recYear, MON.indexOf(mon), +d, +h, +mi, +s))
    const day = d.startsWith(' ') || d.length === 1 ? String(t.getUTCDate()).padStart(2, ' ') : p2(t.getUTCDate())
    return `${start}${MON[t.getUTCMonth()]} ${day} ${p2(t.getUTCHours())}:${p2(t.getUTCMinutes())}:${p2(t.getUTCSeconds())}`
  }],
]
function moved(ms) {
  return new Date(ms + shift * 1000)
}
function moveLogTimes(s) {
  if (!/\d\d:\d\d:\d\d/.test(s)) return s
  for (const [re, fn] of LOG_DATES) s = s.replace(re, fn)
  return s
}

// ---- helpers ----

const now = () => new Date().toISOString().replace(/\.\d+Z$/, 'Z')
const clone = (v) => (v === undefined ? v : JSON.parse(JSON.stringify(v)))
const list = (v) => (Array.isArray(v) ? v : [])
const ok = (body = { ok: true }, status = 200) => ({ status, body })
const fail = (status, error, detail) => ({ status, body: detail === undefined ? { error } : { error, detail } })
const unavailable = () => fail(403, UNAVAILABLE)
const nextId = () => ++S.seq
const enc = encodeURIComponent

function sites() {
  return list(G['api/sites']?.sites)
}
function siteById(id) {
  return sites().find((s) => s.id === Number(id))
}
// copies every recorded answer of one object to a new one: "api/sites/6/…"
// becomes "api/sites/<id>/…", with the template's names replaced
function copyKeys(prefix, fromId, toId, swaps) {
  const head = `${prefix}/${fromId}`
  for (const p of Object.keys(G)) {
    if (p !== head && !p.startsWith(head + '/') && !p.startsWith(head + '?')) continue
    let text = JSON.stringify(G[p])
    for (const [a, b] of swaps) text = text.split(a).join(b)
    text = text.replace(new RegExp(`"(id|site_id)":${fromId}\\b`, 'g'), `"$1":${toId}`)
    G[`${prefix}/${toId}` + p.slice(head.length)] = JSON.parse(text)
  }
}
function filesKey(path) {
  return `api/files?path=${enc(path)}`
}
function addEntry(dir, entry) {
  const l = G[filesKey(dir)]
  if (!l) return
  l.entries = [...list(l.entries).filter((e) => e.name !== entry.name), entry].sort((a, b) => (a.type === b.type ? a.name.localeCompare(b.name) : a.type === 'dir' ? -1 : 1))
}
function removeEntry(dir, name) {
  const l = G[filesKey(dir)]
  if (l) l.entries = list(l.entries).filter((e) => e.name !== name)
}
const dirEntry = (name, owner = 'root') => ({ name, type: 'dir', size: 4096, mode: '0750', owner, group: owner, modified: now() })

// ---- jobs ----

const GENERIC_LOGS = {
  install: ['Updating the package lists', 'Installing the packages', 'Starting the service', 'Done'],
  site_delete: ['Stopping the website', 'Removing the web server configuration', 'Removing the website files', 'Removing the Linux user', 'Done'],
  db_delete: ['Keeping a copy of the database for 14 days', 'Removing the database and its user', 'Done'],
  restore: ['Checking the backup', 'Restoring the files', 'Restoring the database', 'Done'],
  issue_ssl: ['Asking Let\'s Encrypt for a certificate', 'Answering the HTTP challenge', 'Certificate received', 'Reloading the web server', 'Done'],
  app: ['Creating the database', 'Database created', 'Downloading the application', 'Installing the application', 'Setting up the website', 'Done'],
  docker: ['Pulling the images', 'Creating the containers', 'Starting the containers', 'Done'],
  generic: ['Starting', 'Working', 'Done'],
}
function logFor(kind, target) {
  const rec = joblogs[kind]
  if (rec) return rec.log.map((l) => (rec.target ? l.split(rec.target).join(target || rec.target) : l))
  if (kind.startsWith('install_') && kind !== 'install_software' && kind !== 'install_web' && kind !== 'install_db' && kind !== 'install_fail2ban') return GENERIC_LOGS.app
  if (/^(install|remove|update)_|_version$|php_extension|redis_secure/.test(kind)) return GENERIC_LOGS.install
  if (/^compose_|docker_run|image_prune|uninstall_app/.test(kind)) return GENERIC_LOGS.docker
  return GENERIC_LOGS[kind] || GENERIC_LOGS.generic
}
function startJob(kind, target = '', onDone, log) {
  const lines = log || logFor(kind, target)
  const job = { id: 'demo' + (nextId() * 7919).toString(36).padStart(12, '0'), kind, target, status: 'running', log: [], started: now(), t0: Date.now(), dur: Math.min(1500 + lines.length * 300, 4500), lines, onDone }
  S.jobs.unshift(job)
  return snapshot(job)
}
function advance(job) {
  if (job.status !== 'running') return
  const elapsed = Date.now() - job.t0
  job.log = job.lines.slice(0, Math.max(1, Math.ceil((elapsed / job.dur) * job.lines.length)))
  if (elapsed >= job.dur) {
    job.status = 'succeeded'
    job.finished = now()
    job.log = job.lines
    try {
      job.onDone?.()
    } catch (e) {
      console.warn('demo: job', job.kind, e)
    }
  }
}
function snapshot(job) {
  advance(job)
  const s = { id: job.id, kind: job.kind, target: job.target, status: job.status, log: [...job.log], started: job.started }
  if (job.finished) s.finished = job.finished
  return s
}
function summary(s) {
  return { id: s.id, kind: s.kind, target: s.target, status: s.status, last: s.log[s.log.length - 1] || '', lines: s.log.length, started: s.started, ...(s.finished ? { finished: s.finished } : {}), ...(s.aside ? { aside: true } : {}) }
}
function allJobs() {
  return [...S.jobs.map(snapshot), ...list(G['api/jobs']?.jobs)]
}

// ---- GET ----

function get(path, p, q) {
  if (p === 'api/auth/me') return S.signedIn ? ok(G['api/auth/me']) : fail(401, 'unauthorized')
  if (!S.signedIn) return fail(401, 'unauthorized')
  if (BLOCKED_GET.some((re) => re.test(p))) return unavailable()
  if (p === 'api/jobs') return ok({ jobs: allJobs() })
  if (p === 'api/jobs/summary') return ok({ jobs: allJobs().map(summary) })
  let m = /^api\/jobs\/([^/]+)$/.exec(p)
  if (m) {
    const j = S.jobs.find((x) => x.id === m[1])
    if (j) return ok(snapshot(j))
  }
  if (p === 'api/system/stats' && G[p]) {
    // a little movement, as a live server has
    const s = clone(G[p])
    const wave = Math.sin(Date.now() / 9000)
    s.cpu_percent = Math.max(2, Math.min(96, 14 + 9 * wave + Math.random() * 6))
    s.load1 = Math.max(0.05, +(0.35 + 0.25 * wave + Math.random() * 0.1).toFixed(2))
    s.mem_used = Math.round(s.mem_total * (0.43 + 0.02 * wave))
    return ok(s)
  }
  if (p === 'api/files/search') return ok(searchFiles(q.get('path') || '/var/www', (q.get('name') || '').toLowerCase()))
  if (p === 'api/files/size') return ok({ path: q.get('path'), bytes: folderSize(q.get('path') || '/'), files: 0, truncated: false })
  if (p === 'api/files/trash' && !G[path]) {
    const root = (q.get('path') || '').split('/').slice(0, 4).join('/')
    const site = root.split('/')[3] || ''
    return ok({ site, root, entries: [], count: 0, total_size: 0, truncated: false, max_age_days: 30 })
  }
  if (p === 'api/files' && !G[path]) {
    const dir = q.get('path') || '/var/www'
    if (dir.startsWith('/var/www/')) return ok({ path: dir, site: dir.split('/')[3], entries: [], truncated: false })
    return unavailable()
  }
  if (path in G) return ok(G[path])
  if (path in other) return other[path]
  // the same route with other values in the query (another range, sort…)
  if (q.toString()) {
    const k = Object.keys(G).find((x) => x.split('?')[0] === p)
    if (k) return ok(G[k])
  }
  if (p in G) return ok(G[p])
  return unavailable()
}

function walkFiles(prefix, fn) {
  for (const [k, v] of Object.entries(G)) {
    if (!k.startsWith('api/files?path=')) continue
    const dir = decodeURIComponent(k.slice('api/files?path='.length))
    if (dir === prefix || dir.startsWith(prefix.replace(/\/$/, '') + '/')) for (const e of list(v.entries)) fn(dir, e)
  }
}
function searchFiles(dir, name) {
  const hits = []
  let walked = 0
  walkFiles(dir, (d, e) => {
    walked++
    if (name && e.name.toLowerCase().includes(name) && hits.length < 200) hits.push({ path: `${d}/${e.name}`, type: e.type, size: e.size })
  })
  return { hits, walked, truncated: false }
}
function folderSize(dir) {
  let n = 0
  walkFiles(dir, (d, e) => {
    if (e.type !== 'dir') n += e.size || 0
  })
  return n || 4096
}

// ---- POST, PUT, DELETE ----

// What needs a real server: shells, file editing and uploads, imports,
// downloads, the database tools, updates and restarts, two-factor sign-in,
// and anything that reaches outside services.
const BLOCKED_GET = [
  /^api\/terminal$/, /^api\/docker\/containers\/[^/]+\/terminal$/, /^api\/wordpress\/signin$/,
  /^api\/files\/download$/, /^api\/backups\/[^/]+\/download$/, /^api\/(postgres\/)?databases\/[^/]+\/export$/,
]
const BLOCKED = [
  'POST api/auth/2fa/setup', 'POST api/auth/2fa/enable', 'POST api/auth/2fa/disable', 'POST api/auth/password',
  'POST api/dbtools/ticket',
  'PUT api/files/content', 'POST api/files/upload', 'POST api/files/fetch',
  'POST api/import', 'POST api/import/{id}/run', 'POST api/import/{id}/stop', 'POST api/databases/{id}/import', 'POST api/postgres/databases/{id}/import',
  'POST api/backups/remote-import', 'POST api/backups/remote-scan', 'POST api/backups/{id}/panel-restore', 'POST api/backups/{id}/upload',
  'POST api/backups/gdrive/connect', 'PUT api/backups/gdrive', 'PUT api/backups/storage', 'PUT api/backups/sftp',
  'POST api/wordpress/{id}/login', 'POST api/wordpress/{id}/extensions/upload',
  'POST api/panel/update', 'POST api/software/{id}/update', 'POST api/system/updates/install', 'POST api/db/upgrade', 'POST api/postgres/upgrade', 'POST api/db/switch',
  'POST api/system/reboot', 'POST api/panel/restart', 'POST api/panel/certificate', 'POST api/setup',
  'POST api/settings/dns-providers', 'POST api/settings/dns-providers/{id}/test', 'PUT api/settings/dns-providers/{id}',
  'POST api/alerts/test', 'POST api/alerts/report/test', 'POST api/mail-relay/test', 'PUT api/mail-relay',
  'POST api/apps/catalog/refresh', 'POST api/sites/{id}/git/deploy', 'PUT api/sites/{id}/git', 'POST api/sites/{id}/git/key', 'POST api/sites/{id}/git/secret',
  'PUT api/settings/cloudflare', 'POST api/sites/{id}/dns/apply', 'POST api/dns/zones/{zone}/mail/apply', 'POST api/dns/zones/{zone}/purge',
  'POST api/docker/registries/test',
].map((r) => {
  const [method, pattern] = r.split(' ')
  return [method, new RegExp('^' + pattern.replace(/[.]/g, '\\.').replace(/\{\w+\}/g, '[^/]+') + '$')]
})

// The job kinds the route table cannot read (the Go code picks them at run time).
const JOB_KINDS = {
  'DELETE api/databases/{id}': 'db_delete', 'POST api/db/restart': 'db_restart', 'PUT api/docker/compose/{name}': 'compose_save',
  'POST api/docker/compose': 'compose_create', 'POST api/files/paste': 'files_copy', 'DELETE api/postgres/databases/{id}': 'pg_db_delete',
  'POST api/postgres/restart': 'pg_restart', 'POST api/sites/{id}/wordpress': 'install_wordpress', 'POST api/sites/{id}/apps/{app}': 'install_*',
  'POST api/wordpress/{id}/extensions': 'wp_extension_install',
}

function route(method, p) {
  for (const [m, re, kind, jobKind, names] of routes) {
    if (m !== method) continue
    const x = re.exec(p)
    if (!x) continue
    const params = {}
    names.forEach((n, i) => (params[n] = decodeURIComponent(x[i + 1])))
    return { kind, jobKind, params, pattern: re.source }
  }
  return null
}

function siteJSON(id) {
  return siteById(id) || null
}

// Actions that change the sample data. Each gets (params, body, query).
const ACTIONS = [
  ['POST', /^api\/auth\/login$/, () => ((S.signedIn = true), ok(G['api/auth/me']))],
  ['POST', /^api\/auth\/logout$/, () => ((S.signedIn = false), ok())],

  // Websites
  ['POST', /^api\/sites$/, (_, b) => createSite(b)],
  ['DELETE', /^api\/sites\/(\d+)$/, ([id]) => {
    const s = siteById(id)
    if (!s) return fail(404, 'site_not_found')
    return ok({ job: startJob('site_delete', s.domain, () => deleteSite(s)) }, 202)
  }],
  ['PUT', /^api\/sites\/(\d+)\/(note|access|options|proxy|cloudflare-ip|page-cache|hsts)$/, ([id, what], b) => {
    const s = siteById(id)
    if (!s) return fail(404, 'site_not_found')
    const map = { 'page-cache': { enabled: 'page_cache' }, hsts: { enabled: 'hsts', subdomains: 'hsts_subdomains' }, 'cloudflare-ip': { enabled: 'cf_real_ip' } }[what] || {}
    for (const [k, v] of Object.entries(b || {})) {
      const key = map[k] || k
      if (key in s) s[key] = v
    }
    return ok(s)
  }],
  ['PUT', /^api\/sites\/(\d+)\/settings$/, ([id], b) => {
    const s = siteById(id)
    if (!s) return fail(404, 'site_not_found')
    for (const [k, v] of Object.entries(b || {})) if (k in s) s[k] = v
    return ok({ site: s, reissue_needed: false })
  }],
  ['POST', /^api\/sites\/(\d+)\/force-https$/, ([id], b) => {
    const s = siteById(id)
    if (!s) return fail(404, 'site_not_found')
    s.force_https = b?.enabled ?? !s.force_https
    return ok(s)
  }],
  ['POST', /^api\/sites\/(\d+)\/ssl$/, ([id]) => {
    const s = siteById(id)
    if (!s) return fail(404, 'site_not_found')
    return ok(startJob('issue_ssl', s.domain, () => {
      s.ssl = true
      s.ssl_source = 'letsencrypt'
      s.cert_expires = new Date(Date.now() + 90 * 86400e3).toISOString().replace(/\.\d+Z$/, 'Z')
    }), 202)
  }],
  ['DELETE', /^api\/sites\/(\d+)\/ssl$/, ([id]) => {
    const s = siteById(id)
    if (!s) return fail(404, 'site_not_found')
    Object.assign(s, { ssl: false, force_https: false, hsts: false, cert_expires: null, ssl_source: '' })
    return ok(s)
  }],
  ['PUT', /^api\/sites\/(\d+)\/sftp$/, ([id], b) => {
    const s = siteById(id)
    const k = `api/sites/${id}/sftp`
    if (s && typeof b?.enabled === 'boolean') s.sftp = b.enabled
    if (G[k]) {
      if (typeof b?.enabled === 'boolean') G[k].enabled = b.enabled
      if (b?.generate_password || b?.password) G[k].has_password = true
      if (b?.remove_password) G[k].has_password = false
      if (typeof b?.keys === 'string') G[k].keys = b.keys
    }
    return ok(G[k] ? { ...G[k], ...(b?.generate_password ? { password: 'demo-password-1' } : {}) } : { enabled: !!b?.enabled })
  }],
  ['POST', /^api\/sites\/(\d+)\/(wordpress|apps\/([\w-]+))$/, ([id, , app], b) => installPHPApp(Number(id), app || 'wordpress', b)],
  ['PUT', /^api\/sites\/(\d+)\/protect$/, ([id], b) => setProtect(Number(id), b)],
  ['PUT', /^api\/sites\/(\d+)\/redirects$/, ([id], b) => setRedirects(Number(id), b)],

  // App store
  ['POST', /^api\/apps\/([\w-]+)\/check$/, ([app], b) => {
    const cat = list(G['api/apps']?.apps).find((a) => a.id === app)
    if (!cat) return fail(404, 'unknown_app', app)
    const c = cat.check || {}
    const res = { ok: true, refusals: list(c.refusals), warnings: list(c.warnings), memory_limit_mb: c.memory_limit_mb || 0 }
    const domain = String(b?.domain || '').trim().toLowerCase()
    let err = null
    if (cat.kind === 'docker') {
      if (!domain) err = ['invalid_domain', '']
      else if (!DOMAIN.test(domain)) err = ['invalid_domain', domain]
      else if (sites().some((s) => s.domain === domain || list(s.aliases).includes(domain))) err = ['domain_exists', domain]
    } else if (b?.site_id) {
      const s = siteById(b.site_id)
      if (!s) err = ['site_not_found', '']
      else if (s.app) err = ['app_exists', s.app]
    }
    if (err) Object.assign(res, { ok: false, error: err[0], detail: err[1] })
    return ok(res)
  }],
  ['POST', /^api\/apps\/([\w-]+)\/install$/, ([app], b) => installApp(app, b)],
  ['DELETE', /^api\/apps\/installed\/([^/]+)$/, ([name]) => {
    const l = G['api/apps/installed']
    const a = list(l?.installed).find((x) => x.name === name)
    if (!a) return fail(404, 'not_found')
    return ok({ job: startJob('uninstall_app', a.domain || name, () => setInstalled(list(l.installed).filter((x) => x.name !== name))) }, 202)
  }],
  ['POST', /^api\/apps\/installed\/([^/]+)\/(start|stop|restart)$/, ([name, action]) => {
    const a = list(G['api/apps/installed']?.installed).find((x) => x.name === name)
    if (a) a.status = action === 'stop' ? 'exited' : 'running'
    return ok()
  }],

  // Databases
  ['POST', /^api\/databases$/, (_, b) => createDatabase(b)],
  ['DELETE', /^api\/databases\/(\d+)$/, ([id]) => {
    const l = G['api/databases']
    const d = list(l?.databases).find((x) => x.id === Number(id))
    if (!d) return fail(404, 'not_found')
    return ok({ job: startJob('db_delete', d.name, () => (l.databases = l.databases.filter((x) => x.id !== d.id))) }, 202)
  }],
  ['POST', /^api\/databases\/(\d+)\/password$/, ([id]) => {
    const c = G[`api/databases/${id}/credentials`]
    return c ? ok({ ...c, password: 'demo-password-2' }) : fail(404, 'not_found')
  }],

  // Cron jobs
  ['POST', /^api\/cron$/, (_, b) => {
    if (badEvery(b?.schedule)) return fail(400, 'invalid_cron_every', String(b.schedule))
    const id = nextId()
    G['api/cron'].jobs = [...list(G['api/cron']?.jobs), { id, name: b?.name || '', schedule: b?.schedule || '', command: b?.command || '', run_as: b?.run_as || 'root', enabled: b?.enabled !== false }]
    G[`api/cron/${id}/log`] = { log: '' }
    return ok({ id })
  }],
  ['PUT', /^api\/cron\/(\d+)$/, ([id], b) => {
    const c = list(G['api/cron']?.jobs).find((x) => x.id === Number(id))
    if (!c) return fail(404, 'not_found')
    if (badEvery(b?.schedule)) return fail(400, 'invalid_cron_every', String(b.schedule))
    for (const k of ['name', 'schedule', 'command', 'run_as', 'enabled']) if (b && k in b) c[k] = b[k]
    return ok({ id: c.id })
  }],
  ['DELETE', /^api\/cron\/(\d+)$/, ([id]) => {
    G['api/cron'].jobs = list(G['api/cron']?.jobs).filter((x) => x.id !== Number(id))
    return ok()
  }],
  ['POST', /^api\/cron\/(\d+)\/run$/, ([id]) => {
    const c = list(G['api/cron']?.jobs).find((x) => x.id === Number(id))
    return ok(startJob('cron_run', c?.name || '', null), 202)
  }],

  // Programs
  ['POST', /^api\/daemons$/, (_, b) => {
    const id = nextId()
    const s = siteById(b?.site_id)
    const tpl = clone(list(G['api/daemons']?.daemons)[0] || {})
    const d = { ...tpl, id, name: b?.name || 'program', site_id: s?.id || 0, site: s?.domain || '', user: s?.sys_user || 'root', command: b?.command || '', dir: b?.dir || '', env: b?.env || [], ports: b?.ports || [], enabled: true, created_at: now(), unit: `panel-daemon-${id}.service`, status: { active: 'active', sub: 'running', restarts: 0, pid: 20000 + (id % 9000), memory: 6 << 20, since: now() } }
    G['api/daemons'].daemons = [...list(G['api/daemons']?.daemons), d]
    G[`api/daemons/${id}/logs`] = { log: '' }
    return ok({ id })
  }],
  ['PUT', /^api\/daemons\/(\d+)$/, ([id], b) => {
    const d = list(G['api/daemons']?.daemons).find((x) => x.id === Number(id))
    if (!d) return fail(404, 'not_found')
    for (const k of ['name', 'command', 'dir', 'env', 'ports']) if (b && k in b) d[k] = b[k]
    return ok({ id: d.id })
  }],
  ['DELETE', /^api\/daemons\/(\d+)$/, ([id]) => {
    G['api/daemons'].daemons = list(G['api/daemons']?.daemons).filter((x) => x.id !== Number(id))
    return ok()
  }],
  ['POST', /^api\/daemons\/(\d+)\/(start|stop|restart|enable|disable)$/, ([id, action]) => {
    const d = list(G['api/daemons']?.daemons).find((x) => x.id === Number(id))
    if (d) {
      if (action === 'enable' || action === 'disable') d.enabled = action === 'enable'
      const on = action !== 'stop' && action !== 'disable'
      d.status = { ...d.status, active: on ? 'active' : 'inactive', sub: on ? 'running' : 'dead', since: now() }
    }
    return ok()
  }],

  // Docker
  ['POST', /^api\/docker\/containers\/([^/]+)\/(start|stop|restart|remove|pause|unpause|kill)$/, ([id, action]) => {
    const l = G['api/docker']
    const c = list(l?.containers).find((x) => x.id === id || x.name === id)
    if (!c) return fail(404, 'not_found')
    if (action === 'remove') {
      l.containers = l.containers.filter((x) => x !== c)
      for (const n of list(G['api/docker/networks']?.networks)) n.containers = list(n.containers).filter((x) => x.name !== c.name)
    } else if (action === 'stop' || action === 'kill') Object.assign(c, { state: 'exited', status: 'Exited (0) just now' })
    else if (action === 'pause') Object.assign(c, { state: 'paused', status: 'Up 1 second (Paused)' })
    else Object.assign(c, { state: 'running', status: 'Up 1 second' })
    // the Networks tab shows the containers' state too
    for (const n of list(G['api/docker/networks']?.networks)) for (const m of list(n.containers)) if (m.name === c.name) m.state = c.state
    return ok()
  }],
  ['POST', /^api\/docker\/compose\/([^/]+)\/(start|stop|restart|down|update)$/, ([name, action]) => {
    const p = list(G['api/docker/compose']?.projects).find((x) => x.name === name)
    if (!p) return fail(404, 'not_found')
    return ok({ job: startJob(`compose_${action}`, name, () => {
      const on = action !== 'stop' && action !== 'down'
      Object.assign(p, { state: on ? 'running' : 'exited', status: on ? `running(${p.containers})` : `exited(${p.containers})`, running: on ? p.containers : 0, updated: now() })
      for (const c of list(G['api/docker']?.containers)) if (c.name.startsWith(`panel-${name}-`)) Object.assign(c, on ? { state: 'running', status: 'Up 2 seconds' } : { state: 'exited', status: 'Exited (0) just now' })
    }) }, 202)
  }],
  ['POST', /^api\/docker\/compose$/, (_, b) => {
    const name = String(b?.name || '').trim()
    if (!/^[a-z0-9][a-z0-9_-]{0,62}$/.test(name)) return fail(400, 'invalid_project_name', name)
    if (list(G['api/docker/compose']?.projects).some((x) => x.name === name)) return fail(409, 'project_exists', name)
    return ok({ job: startJob('compose_create', name, () => {
      const n = Math.max(1, (String(b?.yaml || '').match(/^ {2}[\w.-]+:\s*$/gm) || []).length)
      G['api/docker/compose'].projects = [...list(G['api/docker/compose']?.projects), { name, state: 'running', status: `running(${n})`, running: n, containers: n, updated: now() }]
      G[`api/docker/compose/${name}`] = { name, yaml: b?.yaml || '' }
      G[`api/docker/compose/${name}/logs`] = { log: '' }
    }) }, 202)
  }],
  ['PUT', /^api\/docker\/compose\/([^/]+)$/, ([name], b) => ok({ job: startJob('compose_save', name, () => (G[`api/docker/compose/${name}`] = { ...(G[`api/docker/compose/${name}`] || {}), name, yaml: b?.yaml || '' })) }, 202)],
  ['DELETE', /^api\/docker\/compose\/([^/]+)$/, ([name]) => ok({ job: startJob('compose_delete', name, () => {
    G['api/docker/compose'].projects = list(G['api/docker/compose']?.projects).filter((x) => x.name !== name)
    G['api/docker'].containers = list(G['api/docker']?.containers).filter((c) => !c.name.startsWith(`panel-${name}-`))
  }) }, 202)],
  ['POST', /^api\/docker\/networks$/, (_, b) => createNetwork(b)],
  ['DELETE', /^api\/docker\/networks\/([^/]+)$/, ([name]) => deleteNetwork(name)],
  ['POST', /^api\/docker\/networks\/([^/]+)\/([^/]+)$/, ([name, action], b) => connectNetwork(name, action, b)],
  ['POST', /^api\/docker\/volumes$/, (_, b) => createVolume(b)],
  ['DELETE', /^api\/docker\/volumes\/([^/]+)$/, ([name], b) => deleteVolume(name, b)],
  ['POST', /^api\/docker\/volumes\/prune$/, (_, b) => pruneVolumes(b)],
  ['POST', /^api\/docker\/images\/pull$/, (_, b) => pullImage(b)],
  ['POST', /^api\/docker\/registries$/, (_, b) => saveRegistry(null, b)],
  ['PUT', /^api\/docker\/registries\/(\d+)$/, ([id], b) => saveRegistry(Number(id), b)],
  ['DELETE', /^api\/docker\/registries\/(\d+)$/, ([id]) => {
    const l = G['api/docker/registries']
    if (!list(l?.registries).some((r) => r.id === Number(id))) return fail(404, 'not_found')
    l.registries = l.registries.filter((r) => r.id !== Number(id))
    return { status: 204, body: null }
  }],

  // Backups
  ['POST', /^api\/backups$/, (_, b) => {
    const kind = b?.kind || 'site'
    const target = b?.target || (kind === 'panel' ? G['api/system/info']?.hostname || 'web-01' : '')
    return ok(startJob('backup', target, () => {
      const l = G['api/backups']
      const like = list(l.backups).find((x) => x.kind === kind && x.target === target) || list(l.backups).find((x) => x.kind === kind) || {}
      const stamp = new Date().toISOString().replace(/[-:]/g, '').replace('T', '-').slice(0, 15)
      l.backups = [{ ...like, id: nextId(), kind, target, name: `${target}_${stamp}.tar.gz`, size: like.size || 4096, local: true, remote: false, remotes: [], encrypted: [], scheduled: false, created_at: now(), exists: true, found: false }, ...list(l.backups)]
    }), 202)
  }],
  ['DELETE', /^api\/backups\/(\d+)$/, ([id]) => {
    G['api/backups'].backups = list(G['api/backups']?.backups).filter((x) => x.id !== Number(id))
    return ok()
  }],
  ['POST', /^api\/backups\/schedules$/, (_, b) => {
    const s = { id: nextId(), kind: b?.kind || 'site', target: b?.target || '*', frequency: b?.frequency || 'daily', hour: b?.hour ?? 3, minute: 0, weekday: b?.weekday ?? 0, every_hours: b?.every_hours ?? 0, keep: b?.keep ?? 7, remote: !!b?.remote, exclude: b?.exclude || [], skip: b?.skip || [] }
    G['api/backups'].schedules = [...list(G['api/backups']?.schedules), s]
    return ok(s, 201)
  }],
  ['DELETE', /^api\/backups\/schedules\/(\d+)$/, ([id]) => {
    G['api/backups'].schedules = list(G['api/backups']?.schedules).filter((x) => x.id !== Number(id))
    return ok()
  }],

  // Firewall and services
  ['POST', /^api\/security\/firewall\/rules$/, (_, b) => {
    const fw = G['api/security']?.firewall
    if (!fw) return ok()
    const to = b?.port ? `${b.port}${b.proto && b.proto !== 'any' ? '/' + b.proto : ''}` : 'Anywhere'
    const rule = { number: 0, to, action: String(b?.action || 'allow').toUpperCase(), from: b?.from || 'Anywhere', comment: b?.comment || '', v6: false, protected: false }
    fw.rules = [...list(fw.rules), rule].map((r, i) => ({ ...r, number: i + 1 }))
    return ok()
  }],
  ['POST', /^api\/security\/firewall\/rules\/delete$/, (_, b) => {
    const fw = G['api/security']?.firewall
    if (fw) fw.rules = list(fw.rules).filter((r) => r.number !== b?.number).map((r, i) => ({ ...r, number: i + 1 }))
    return ok()
  }],
  ['POST', /^api\/services\/([^/]+)\/(start|stop|restart|reload|enable|disable)$/, ([name, action]) => {
    const s = list(G['api/services']?.services).find((x) => x.name === name)
    if (s) {
      if (action === 'enable' || action === 'disable') s.enabled = action === 'enable'
      else Object.assign(s, action === 'stop' ? { active: 'inactive', sub: 'dead' } : { active: 'active', sub: 'running', since: now() })
    }
    return ok()
  }],
  ['POST', /^api\/system\/processes\/(\d+)\/kill$/, ([pid]) => {
    for (const k of Object.keys(G)) if (k.startsWith('api/system/processes')) G[k].processes = list(G[k].processes).filter((x) => x.pid !== Number(pid))
    return ok()
  }],
  // System updates: the check and the automatic updates (installing them
  // needs a real server)
  ['POST', /^api\/system\/updates\/check$/, () => ok(startJob('os_updates_check', '', () => {
    if (G['api/system/updates']) G['api/system/updates'].checked_at = now()
  }), 202)],
  ['PUT', /^api\/system\/updates\/auto$/, (_, b) => {
    const u = G['api/system/updates']
    if (u) u.auto = { installed: true, enabled: !!b?.enabled }
    return ok()
  }],
  ['POST', /^api\/security\/check$/, () => {
    const c = G['api/security/check']
    if (c?.report) c.report.checked_at = now()
    return ok(c)
  }],

  // DNS
  ['POST', /^api\/dns\/zones\/([^/]+)\/records$/, ([zone], b) => {
    const r = G[`api/dns/zones/${zone}/records`]
    if (!r) return fail(404, 'not_found')
    const z = r.zone?.name || ''
    const name = !b?.name || b.name === '@' ? z : b.name.endsWith(z) ? b.name : `${b.name}.${z}`
    const rec = { id: String(nextId()), type: b?.type || 'A', name, content: b?.content || '', proxied: !!b?.proxied, proxiable: /^(A|AAAA|CNAME)$/.test(b?.type || ''), ttl: b?.ttl || 1, ...(b?.priority ? { priority: b.priority } : {}) }
    r.records = [...list(r.records), rec]
    return ok(rec, 201)
  }],
  ['PUT', /^api\/dns\/zones\/([^/]+)\/records\/([^/]+)$/, ([zone, id], b) => {
    const rec = list(G[`api/dns/zones/${zone}/records`]?.records).find((x) => String(x.id) === id)
    if (!rec) return fail(404, 'not_found')
    for (const k of ['type', 'content', 'proxied', 'ttl', 'priority']) if (b && k in b) rec[k] = b[k]
    return ok(rec)
  }],
  ['DELETE', /^api\/dns\/zones\/([^/]+)\/records\/([^/]+)$/, ([zone, id]) => {
    const r = G[`api/dns/zones/${zone}/records`]
    if (r) r.records = list(r.records).filter((x) => String(x.id) !== id)
    return { status: 204, body: null }
  }],

  // Software, PHP extensions
  ['POST', /^api\/software\/([\w.-]+)\/(install|remove)$/, ([id, action]) => {
    const item = list(G['api/software']?.items).find((x) => x.id === id)
    return ok(startJob(action === 'install' ? 'install_software' : 'remove_software', item?.name || id, () => {
      if (item) item.installed = action === 'install'
    }), 202)
  }],
  ['POST', /^api\/php\/([\d.]+)\/extensions\/([\w-]+)$/, ([v, ext]) => ok(startJob('php_extension', `php${v}-${ext}`, () => setExt(v, ext, true)), 202)],
  ['DELETE', /^api\/php\/([\d.]+)\/extensions\/([\w-]+)$/, ([v, ext]) => ok(startJob('php_extension', `php${v}-${ext}`, () => setExt(v, ext, false)), 202)],

  // API keys
  ['POST', /^api\/settings\/api-keys$/, (_, b) => {
    const key = { id: nextId(), name: b?.name || 'key', prefix: 'nefo_demo00', access: b?.access || 'read', addresses: b?.addresses || [], created_at: now(), expires_at: b?.expires_days ? new Date(Date.now() + b.expires_days * 86400e3).toISOString() : null, expired: false, last_used_at: null, last_used_ip: '' }
    G['api/settings/api-keys'].keys = [...list(G['api/settings/api-keys']?.keys), key]
    return ok({ key, token: 'nefo_demo00_this-is-not-a-real-key' }, 201)
  }],
  ['DELETE', /^api\/settings\/api-keys\/(\d+)$/, ([id]) => {
    G['api/settings/api-keys'].keys = list(G['api/settings/api-keys']?.keys).filter((x) => x.id !== Number(id))
    return ok()
  }],

  // Files: folders and names change in the listings; contents never.
  ['POST', /^api\/files\/mkdir$/, (_, b) => {
    const p = String(b?.path || '')
    const i = p.lastIndexOf('/')
    addEntry(p.slice(0, i) || '/', dirEntry(p.slice(i + 1)))
    G[filesKey(p)] = { path: p, entries: [], truncated: false }
    return ok()
  }],
  ['POST', /^api\/files\/rename$/, (_, b) => {
    const from = String(b?.from || b?.path || '')
    const i = from.lastIndexOf('/')
    const dir = from.slice(0, i) || '/'
    const old = from.slice(i + 1)
    const to = String(b?.to || b?.name || '')
    const name = to.includes('/') ? to.slice(to.lastIndexOf('/') + 1) : to
    const l = G[filesKey(dir)]
    const e = list(l?.entries).find((x) => x.name === old)
    if (e && name) e.name = name
    return ok()
  }],
  ['POST', /^api\/files\/(delete|delete-permanently)$/, (_, b) => {
    for (const p of list(b?.paths)) {
      const i = p.lastIndexOf('/')
      removeEntry(p.slice(0, i) || '/', p.slice(i + 1))
    }
    return ok()
  }],
]

function setExt(v, ext, on) {
  const e = list(G[`api/php/${v}`]?.extensions).find((x) => x.name === ext)
  if (e) e.installed = on
}

// A cron job every few seconds: "@every 10s", with one of the panel's
// intervals (internal/cron/seconds.go).
function badEvery(schedule) {
  const s = String(schedule ?? '')
  if (!s.startsWith('@every')) return false
  const m = /^@every ([1-9]\d{0,2})s$/.exec(s)
  return !m || ![5, 10, 15, 20, 30].includes(Number(m[1]))
}

const DOMAIN = /^(?=.{1,253}$)(?!-)([a-z0-9-]{1,63}(?<!-)\.)+[a-z]{2,63}$/

function createSite(b) {
  const domain = String(b?.domain || '').trim().toLowerCase()
  if (!DOMAIN.test(domain)) return fail(400, 'invalid_domain', domain)
  if (sites().some((s) => s.domain === domain || list(s.aliases).includes(domain))) return fail(409, 'domain_exists', domain)
  const kind = b?.proxy_url ? 'proxy' : b?.proxy_port || b?.app_command ? 'app' : b?.php_version ? 'php' : 'static'
  // a recorded website of the same kind is the model
  const tpl = sites().find((s) => (kind === 'php' ? s.php_version && !s.app && !s.ssl : kind === 'static' ? !s.php_version && !s.proxy_port && !s.app : s.proxy_port)) || sites()[0]
  const id = nextId()
  const user = domain.replace(/[^a-z0-9]/g, '_').slice(0, 32)
  const site = {
    ...clone(tpl), id, domain, aliases: list(b?.aliases), sys_user: user, root: `/var/www/${domain}`,
    php_version: kind === 'php' ? b.php_version : '', proxy_port: kind === 'app' ? Number(b.proxy_port) || 0 : 0, app_command: kind === 'app' ? b.app_command || '' : '',
    proxy_url: kind === 'proxy' ? b.proxy_url : undefined, ssl: false, force_https: false, hsts: false, cert_expires: null, ssl_source: '', app: '', sftp: false,
    page_cache: false, note: '', disabled: false, redirect_url: '', auth_user: '', protect_count: 0, redirect_count: 0, file_lock: false, created_at: now(),
  }
  G['api/sites'].sites = [...sites(), site]
  copyKeys('api/sites', tpl.id, id, [[tpl.domain, domain], [tpl.sys_user, user]])
  // a new website has no protected folder and no redirect rule
  G[`api/sites/${id}/protect`] = { paths: [] }
  G[`api/sites/${id}/redirects`] = { rules: [] }
  // its folder in the file manager
  addEntry('/var/www', dirEntry(domain, user))
  const root = `/var/www/${domain}`
  G[filesKey(root)] = { path: root, site: domain, entries: ['logs', 'public', 'tmp'].map((n) => dirEntry(n, user)), truncated: false }
  G[filesKey(root + '/public')] = { path: root + '/public', site: domain, entries: [{ name: 'index.html', type: 'file', size: 615, mode: '0644', owner: user, group: user, modified: now() }], truncated: false }
  for (const k of ['api/backups']) {
    const t = G[k]?.targets
    if (t?.site) t.site = [...t.site, domain].sort()
  }
  return ok(site, 201)
}

function deleteSite(s) {
  G['api/sites'].sites = sites().filter((x) => x.id !== s.id)
  removeEntry('/var/www', s.domain)
  setInstalled(list(G['api/apps/installed']?.installed).filter((a) => a.site_id !== s.id))
  const t = G['api/backups']?.targets
  if (t?.site) t.site = t.site.filter((d) => d !== s.domain)
}

function createDatabase(b) {
  const name = String(b?.name || '').trim().toLowerCase()
  if (!/^[a-z][a-z0-9_]{0,31}$/.test(name)) return fail(400, 'invalid_db_name', name)
  const l = G['api/databases']
  if (list(l?.databases).some((d) => d.name === name)) return fail(409, 'db_exists', name)
  const s = siteById(b?.site_id)
  const id = nextId()
  const d = { id, name, username: name, ...(s ? { site_id: s.id, site_domain: s.domain } : {}), size: 0, remote_hosts: [], missing: false, created_at: now() }
  l.databases = [...list(l.databases), d]
  const creds = { id, name, username: name, password: b?.password || 'demo-password-1', host: 'localhost' }
  G[`api/databases/${id}/credentials`] = creds
  const tplRemote = Object.keys(G).find((k) => /^api\/databases\/\d+\/remote$/.test(k))
  G[`api/databases/${id}/remote`] = tplRemote ? { ...clone(G[tplRemote]), hosts: [] } : { hosts: [] }
  const tplTables = Object.keys(G).find((k) => /^api\/databases\/\d+\/tables$/.test(k))
  G[`api/databases/${id}/tables`] = tplTables ? { ...clone(G[tplTables]), tables: [] } : { tables: [] }
  const t = G['api/backups']?.targets
  if (t?.database) t.database = [...t.database, name].sort()
  return ok(creds, 201)
}

// The installed apps are in two answers: the catalog's and their own.
function setInstalled(l) {
  if (G['api/apps/installed']) G['api/apps/installed'].installed = l
  if (G['api/apps']) G['api/apps'].installed = clone(l)
}

function installPHPApp(siteId, app, b) {
  const s = siteById(siteId)
  if (!s) return fail(404, 'site_not_found')
  if (s.app) return fail(409, 'app_exists', s.app)
  const job = startJob(`install_${app}`, s.domain, () => {
    s.app = app
    const inst = G['api/apps/installed']
    const cat = list(G['api/apps']?.apps).find((a) => a.id === app)
    setInstalled([...list(inst?.installed), { name: s.sys_user, app, kind: 'php', site_id: s.id, domain: s.domain, version: cat?.version || '', catalog_version: cat?.version || '', update_available: false, state: 'ready', status: '' }])
    if (app === 'wordpress') {
      const wp = G['api/wordpress']
      const tpl = list(wp?.sites)[0]
      if (wp && tpl) {
        wp.sites = [...list(wp.sites), { ...tpl, id: s.id, domain: s.domain, url: `${s.ssl ? 'https' : 'http'}://${s.domain}` }]
        copyKeys('api/wordpress', tpl.id, s.id, [[tpl.domain, s.domain]])
      }
    }
  })
  return ok({ job, admin_url: `${s.ssl ? 'https' : 'http'}://${s.domain}/${app === 'wordpress' ? 'wp-admin/' : ''}`, admin_user: b?.admin_user || 'admin', admin_password: b?.admin_password || 'demo-password-1' }, 202)
}

function installApp(app, b) {
  const cat = list(G['api/apps']?.apps).find((a) => a.id === app)
  if (!cat) return fail(404, 'unknown_app', app)
  if (cat.kind === 'php') return installPHPApp(Number(b?.site_id), app, b)
  const domain = String(b?.domain || '').trim().toLowerCase()
  if (domain && !DOMAIN.test(domain)) return fail(400, 'invalid_domain', domain)
  if (domain && sites().some((s) => s.domain === domain)) return fail(409, 'domain_exists', domain)
  const name = domain ? domain.replace(/[^a-z0-9]/g, '_') : app.replace(/[^a-z0-9]/g, '_')
  return ok({ job: startJob(`install_${app}`, domain || app, () => {
    const inst = G['api/apps/installed']
    const tpl = list(inst?.installed).find((a) => a.kind === 'docker') || {}
    let siteId = 0
    if (domain) {
      const r = createSite({ domain, proxy_port: 30000 + (nextId() % 2000) })
      siteId = r.body?.id || 0
      const s = siteById(siteId)
      if (s) s.app = app
    }
    setInstalled([...list(inst?.installed), { ...tpl, name, app, kind: cat.kind || 'docker', site_id: siteId, domain, version: cat.version || '', catalog_version: cat.version || '', update_available: false, state: 'ready', status: 'running' }])
    if (cat.kind === 'service') cat.installed = true
    if (tpl.name) {
      G[`api/apps/installed/${name}/credentials`] = { ...clone(G[`api/apps/installed/${tpl.name}/credentials`] || {}), app, name, url: domain ? `http://${domain}/` : '', admin_url: domain ? `http://${domain}/` : '', secrets: [] }
      G[`api/apps/installed/${name}/logs`] = { log: '' }
    }
    const c = G['api/docker']
    if (c) c.containers = [...list(c.containers), { id: (nextId() * 104729).toString(16).padStart(12, '0').slice(-12), name: `panel-${name}`, image: list(G['api/apps']?.docker).find((d) => d.id === app)?.image || `${app}:latest`, state: 'running', status: 'Up 2 seconds', ports: '' }]
  }) }, 202)
}

// ---- password-protected folders and redirect rules (websites) ----
// The checks are the panel's (internal/hosting/webrules.go), shortened. Only
// user names are kept: a password typed here goes nowhere.

const PROTECT_PATH = /^\/[A-Za-z0-9._~/-]*$/
const AUTH_USER = /^[A-Za-z0-9._-]{1,64}$/
const REDIRECT_FROM = /^\/(?:[A-Za-z0-9._~/-]|%[0-9A-Fa-f]{2})*$/
const REDIRECT_ABS = /^([A-Za-z][A-Za-z0-9+.-]*):\/\/([^/:?#]*)(?::([0-9]{1,5}))?([^?#]*)(?:\?([^#]*))?$/
const REDIRECT_HOST = /^[a-z0-9](?:[a-z0-9-]{0,62})(?:\.[a-z0-9](?:[a-z0-9-]{0,62}))*$/
const REDIRECT_PATH = /^(?:[A-Za-z0-9._~!:@&=+,/-]|%[0-9A-Fa-f]{2})*$/
const REDIRECT_QUERY = /^(?:[A-Za-z0-9._~!:@&=+,/?-]|%[0-9A-Fa-f]{2})*$/
const cleanPath = (p) => !p.includes('//') && !p.includes('..') && !p.split('/').includes('.')
const pathUnder = (p, q) => q === '/' || p === q || p.startsWith(q + '/')

function normProtectPath(p) {
  let v = String(p ?? '').trim()
  if (v.length > 200 || !PROTECT_PATH.test(v) || !cleanPath(v)) return null
  if (v !== '/') v = v.replace(/\/$/, '')
  return v.includes('/.') ? null : v
}

function setProtect(id, b) {
  const s = siteById(id)
  if (!s) return fail(404, 'site_not_found')
  if (!b || typeof b !== 'object') return fail(400, 'bad_request')
  const key = `api/sites/${id}/protect`
  const old = list(G[key]?.paths)
  const input = list(b?.paths)
  if (input.length > 20) return fail(400, 'protect_too_many', '20')
  const out = []
  const seen = new Set()
  for (const p of input) {
    const path = normProtectPath(p?.path)
    if (!path) return fail(400, 'invalid_protect_path', String(p?.path ?? '').slice(0, 80))
    if (seen.has(path.toLowerCase())) return fail(400, 'protect_path_twice', path)
    seen.add(path.toLowerCase())
    const prev = old.find((x) => x.id === p?.id)
    const except = []
    for (const e of list(p?.except)) {
      if (!String(e).trim()) continue
      const x = normProtectPath(e)
      if (!x || x === path || !pathUnder(x, path)) return fail(400, 'invalid_protect_except', String(e).slice(0, 80))
      if (!except.includes(x)) except.push(x)
    }
    if (except.length > 5) return fail(400, 'invalid_protect_except', except.join(' '))
    const users = list(p?.users)
    if (!users.length) return fail(400, 'protect_no_users', path)
    if (users.length > 20) return fail(400, 'protect_too_many_users', '20')
    const names = []
    for (const u of users) {
      const name = String(u?.name ?? '').trim()
      if (!AUTH_USER.test(name)) return fail(400, 'invalid_auth_user')
      if (names.includes(name)) return fail(400, 'protect_user_twice', name)
      const pw = String(u?.password ?? '')
      if (pw && (pw.length < 8 || pw.length > 72)) return fail(400, 'invalid_auth_password')
      if (!pw && !prev?.users.includes(name)) return fail(400, 'protect_password_needed', name)
      names.push(name)
    }
    out.push({ id: prev ? prev.id : (nextId() * 2654435761 % 0xffffffffff).toString(16).padStart(10, '0'), path, except, users: names })
  }
  out.sort((x, y) => (x.path < y.path ? -1 : x.path > y.path ? 1 : 0))
  G[key] = { paths: out }
  s.protect_count = out.length
  s.auth_user = out.find((x) => x.path === '/')?.users[0] || ''
  return ok({ paths: clone(out), site: s })
}

// redirectTarget: http(s)://host[:port][/path][?query] or /path[?query]
function redirectTarget(input) {
  const s = input.trim()
  if (!s || s.length > 1000 || s.startsWith('//')) return null
  const t = { scheme: '', host: '', port: '', path: '', query: '', hasQuery: false }
  let rest = s
  if (!s.startsWith('/')) {
    const m = REDIRECT_ABS.exec(s)
    if (!m) return null
    Object.assign(t, { scheme: m[1].toLowerCase(), host: m[2].toLowerCase(), port: m[3] || '' })
    if (!['http', 'https'].includes(t.scheme) || t.host.length > 253 || !REDIRECT_HOST.test(t.host)) return null
    if (t.port && (+t.port < 1 || +t.port > 65535)) return null
    rest = m[4] + (s.includes('?') ? s.slice(s.indexOf('?')) : '')
  }
  const q = rest.indexOf('?')
  Object.assign(t, { path: q < 0 ? rest : rest.slice(0, q), query: q < 0 ? '' : rest.slice(q + 1), hasQuery: q >= 0 })
  if ((t.path && !t.path.startsWith('/')) || !REDIRECT_PATH.test(t.path) || !REDIRECT_QUERY.test(t.query)) return null
  return t.host || t.path ? t : null
}

function setRedirects(id, b) {
  const s = siteById(id)
  if (!s) return fail(404, 'site_not_found')
  if (!b || typeof b !== 'object') return fail(400, 'bad_request')
  const input = list(b?.rules)
  if (input.length > 100) return fail(400, 'redirect_too_many', '100')
  const names = [s.domain, ...list(s.aliases)]
  const out = []
  for (const r of input) {
    const prefix = !!r?.prefix
    let from = String(r?.from ?? '').trim()
    if (from.length > 200 || !REDIRECT_FROM.test(from) || !cleanPath(from) || /^\/(\.well-known\/acme-challenge|\.panel)(\/|$)/.test(from)) return fail(400, 'invalid_redirect_from', from.slice(0, 80))
    from = from.replace(/%[0-9a-f]{2}/gi, (m) => m.toUpperCase())
    if (prefix && from !== '/') from = from.replace(/\/$/, '')
    const host = String(r?.host ?? '').trim().toLowerCase()
    if (host && (host.startsWith('*.') || !names.includes(host))) return fail(400, 'invalid_redirect_host', host.slice(0, 80))
    const t = redirectTarget(String(r?.to ?? ''))
    if (!t) return fail(400, 'invalid_redirect_to', String(r?.to ?? '').trim().slice(0, 80))
    const rest = prefix && !!r?.rest
    if (rest && t.path.endsWith('/') && !(!t.host && t.path === '/')) t.path = t.path.slice(0, -1)
    const code = Number(r?.code) || 301
    if (![301, 302, 307, 308].includes(code)) return fail(400, 'invalid_redirect_code', String(r?.code))
    // the rule would match the address it sends the visitor to: a loop
    const same = !t.host || (['', '80', '443'].includes(t.port) && names.includes(t.host) && (!host || host === t.host))
    if (same && (prefix ? pathUnder(t.path || '/', from) : (t.path || '/') === from)) return fail(400, 'redirect_loop', from)
    const to = (t.host ? `${t.scheme}://${t.host}${t.port ? ':' + t.port : ''}` : '') + t.path + (t.hasQuery ? '?' + t.query : '')
    out.push({ from, prefix, host, to, code, keep_query: r?.keep_query !== false, rest })
  }
  G[`api/sites/${id}/redirects`] = { rules: out }
  s.redirect_count = out.length
  return ok({ rules: clone(out), site: s })
}

// ---- Docker: networks, volumes, registries, pulls ----

const DOCKER_NAME = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{1,63}$/
const dockerList = (k, field) => {
  const l = G[k]
  if (l && !Array.isArray(l[field])) l[field] = []
  return l ? l[field] : []
}
const shortId = () => (nextId() * 104729 + 0xabc0000000).toString(16).padStart(12, '0').slice(-12)
// the panel's orders (internal/docker): byte order of the names, Docker's
// own networks first, anonymous volumes last
const bytes = (a, b) => (a < b ? -1 : a > b ? 1 : 0)
const netOrder = (x, y) => (y.system ? 1 : 0) - (x.system ? 1 : 0) || bytes(x.name, y.name)
const volOrder = (x, y) => (x.anonymous ? 1 : 0) - (y.anonymous ? 1 : 0) || bytes(x.name, y.name)

function v4(a) {
  const p = String(a).split('.')
  if (p.length !== 4 || p.some((x) => !/^\d{1,3}$/.test(x) || +x > 255)) return null
  return p.reduce((n, x) => n * 256 + +x, 0)
}
const v4s = (n) => [n >>> 24, (n >>> 16) & 255, (n >>> 8) & 255, n & 255].join('.')
function cidr(s) {
  const m = /^([\d.]+)\/(\d{1,2})$/.exec(String(s))
  const a = m && v4(m[1])
  if (a === null || !m || +m[2] > 32) return null
  const bits = +m[2]
  const size = 2 ** (32 - bits)
  return { addr: a, bits, base: a - (a % size), size }
}
const overlaps = (x, y) => x.base < y.base + y.size && y.base < x.base + x.size

function createNetwork(b) {
  const l = G['api/docker/networks']
  if (!l) return unavailable()
  const nets = dockerList('api/docker/networks', 'networks')
  const name = String(b?.name ?? '').trim()
  if (!DOCKER_NAME.test(name)) return fail(400, 'invalid_network', name.slice(0, 80))
  const low = name.toLowerCase()
  if (['bridge', 'host', 'none', 'panel-ai', 'panel-services'].includes(low) || low.startsWith('panel-') || low.startsWith('panelapp-')) return fail(400, 'network_name_reserved', name)
  if (nets.some((n) => n.name.toLowerCase() === low)) return fail(409, 'network_exists', name)
  let subnet = String(b?.subnet ?? '').trim()
  let gateway = String(b?.gateway ?? '').trim()
  const taken = nets.flatMap((n) => list(n.subnets)).map(cidr).filter(Boolean)
  let c
  if (!subnet) {
    if (gateway) return fail(400, 'network_gateway_needs_subnet')
    // Docker's own choice: the next free /16 of 172.17.0.0/12
    for (let i = 18; i < 32 && !c; i++) {
      const x = cidr(`172.${i}.0.0/16`)
      if (!taken.some((t) => overlaps(t, x))) c = x
    }
    if (!c) c = cidr('192.168.0.0/20')
    subnet = `${v4s(c.base)}/${c.bits}`
  } else {
    c = cidr(subnet)
    if (!c || c.bits < 8 || c.bits > 29) return fail(400, 'invalid_subnet', subnet.slice(0, 60))
    if (c.addr !== c.base) return fail(400, 'subnet_not_network', `${subnet} → ${v4s(c.base)}/${c.bits}`)
    const reserved = ['0.0.0.0/8', '127.0.0.0/8', '169.254.0.0/16', '224.0.0.0/3'].map(cidr)
    if (reserved.some((r) => overlaps(r, c))) return fail(400, 'invalid_subnet', subnet)
    const other = nets.find((n) => list(n.subnets).some((x) => cidr(x) && overlaps(cidr(x), c)))
    if (other) return fail(400, 'subnet_overlap', `${subnet} (${other.name})`)
    if (overlaps(c, cidr('203.0.113.0/24'))) return fail(400, 'subnet_overlap_host', subnet)
  }
  if (gateway) {
    const g = v4(gateway)
    if (g === null || g <= c.base || g >= c.base + c.size - 1) return fail(400, 'invalid_gateway', `${gateway.slice(0, 60)} (${subnet})`)
    gateway = v4s(g)
  } else gateway = v4s(c.base + 1)
  nets.push({ id: shortId(), name, driver: 'bridge', subnets: [subnet], gateways: [gateway], internal: !!b?.internal, ipv6: false, system: false, owner: null, created: now(), containers: [], custom: false })
  nets.sort(netOrder)
  return ok({ ok: true }, 201)
}

function deleteNetwork(name) {
  const l = G['api/docker/networks']
  const n = list(l?.networks).find((x) => x.name === name)
  if (!n) return fail(404, 'network_not_found', name)
  if (n.system) return fail(400, 'network_system', name)
  if (n.owner) return fail(400, 'network_owned', name)
  if (list(n.containers).length) return fail(400, 'network_in_use', `${name}: ${n.containers.map((c) => c.name).join(', ')}`)
  l.networks = l.networks.filter((x) => x !== n)
  return ok({ ok: true })
}

function connectNetwork(name, action, b) {
  if (action !== 'connect' && action !== 'disconnect') return fail(404, 'not_found')
  const n = list(G['api/docker/networks']?.networks).find((x) => x.name === name)
  if (!n) return fail(404, 'network_not_found', name)
  if (n.driver === 'host' || n.driver === 'null') return fail(400, 'network_system', name)
  const c = list(G['api/docker']?.containers).find((x) => x.name === b?.container || x.id === b?.container)
  if (!c) return fail(404, 'not_found', String(b?.container ?? '').slice(0, 80))
  n.containers = list(n.containers)
  const on = n.containers.find((x) => x.name === c.name)
  if (action === 'disconnect') {
    if (!on) return fail(400, 'network_not_connected', `${c.name} → ${name}`)
    n.containers = n.containers.filter((x) => x !== on)
    c.networks = list(c.networks).filter((x) => x !== name)
    return ok({ ok: true })
  }
  if (on) return fail(400, 'network_connected', `${c.name} → ${name}`)
  const alias = String(b?.alias ?? '').trim()
  if (alias && !/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$/.test(alias)) return fail(400, 'invalid_network_alias', alias.slice(0, 80))
  // the next address after the gateway and the containers'
  const net = cidr(list(n.subnets)[0])
  const used = new Set([...list(n.gateways), ...n.containers.map((x) => x.ip)].map(v4))
  let ip = ''
  if (net) for (let a = net.base + 2; a < net.base + net.size - 1 && !ip; a++) if (!used.has(a)) ip = v4s(a)
  n.containers = [...n.containers, { name: c.name, state: c.state, ...(ip ? { ip } : {}), ...(alias ? { aliases: [alias] } : {}) }].sort((x, y) => bytes(x.name, y.name))
  c.networks = [...new Set([...list(c.networks), name])].sort()
  return ok({ ok: true })
}

function createVolume(b) {
  if (!G['api/docker/volumes']) return unavailable()
  const vols = dockerList('api/docker/volumes', 'volumes')
  const name = String(b?.name ?? '').trim()
  if (!DOCKER_NAME.test(name)) return fail(400, 'invalid_volume', name.slice(0, 80))
  if (vols.some((v) => v.name === name)) return fail(409, 'volume_exists', name)
  vols.push({ name, driver: 'local', created: now(), owner: null, anonymous: false, used_by: [], in_use: false, prunable: true })
  vols.sort(volOrder)
  const sz = G['api/docker/volumes/sizes']
  if (sz?.sizes) sz.sizes[name] = { bytes: 0, truncated: false }
  return ok({ ok: true }, 201)
}

function deleteVolume(name, b) {
  if (String(b?.confirm ?? '') !== name) return fail(400, 'volume_confirm_mismatch')
  const l = G['api/docker/volumes']
  const v = list(l?.volumes).find((x) => x.name === name)
  if (!v) return fail(404, 'volume_not_found', name)
  if (v.in_use || list(v.used_by).length) return fail(400, 'volume_in_use', `${name}: ${list(v.used_by).join(', ')}`)
  l.volumes = l.volumes.filter((x) => x !== v)
  return ok({ ok: true })
}

function pruneVolumes(b) {
  const names = list(b?.names).map(String)
  if (!names.length || names.length > 1000) return fail(400, 'bad_request')
  const bad = names.find((n) => !DOCKER_NAME.test(n) && !/^[a-f0-9]{64}$/.test(n))
  if (bad) return fail(400, 'invalid_volume', bad.slice(0, 80))
  const l = G['api/docker/volumes']
  const gone = names.filter((n) => list(l?.volumes).some((v) => v.name === n && v.prunable && !v.in_use))
  const log = [`Removing ${names.length} unused volumes`, ...gone.map((n) => `Removed ${n}`), 'Done']
  return ok({ job: startJob('volume_prune', '', () => {
    if (l) l.volumes = list(l.volumes).filter((v) => !gone.includes(v.name))
  }, log) }, 202)
}

// registryHost: the registry an image comes from, as Docker reads its name
function registryHost(image) {
  const name = image.split('@')[0]
  const i = name.indexOf('/')
  const first = i < 0 ? '' : name.slice(0, i)
  if (!first || (!/[.:]/.test(first) && first !== 'localhost' && first.toLowerCase() === first)) return 'docker.io'
  const h = first.toLowerCase()
  return ['docker.io', 'index.docker.io', 'registry-1.docker.io'].includes(h) ? 'docker.io' : h
}

function pullImage(b) {
  const image = String(b?.image ?? '').trim()
  if (!image || image.length > 255 || !/^[A-Za-z0-9][A-Za-z0-9._/:@-]*$/.test(image)) return fail(400, 'invalid_image', image.slice(0, 80))
  // with a saved registry's credentials: that needs a real registry
  if (list(G['api/docker/registries']?.registries).some((r) => r.host === registryHost(image))) return unavailable()
  const ref = /[:@][^/]*$/.test(image) ? image : `${image}:latest`
  const log = [`Pulling ${image}`, `Status: Downloaded newer image for ${ref}`, 'Done']
  return ok({ job: startJob('image_pull', image, () => {
    const at = ref.lastIndexOf(':')
    const repo = ref.slice(0, at)
    const tag = ref.slice(at + 1)
    for (const k of ['api/docker', 'api/docker/images']) {
      const l = G[k]
      if (!l) continue
      l.images = list(l.images).filter((x) => x.ref !== ref)
      l.images = [{ id: shortId(), ref, repo, tag, size: '24.1MB', created: '2 weeks ago', created_at: new Date(Date.now() - 14 * 86400e3).toISOString().replace(/\.\d+Z$/, 'Z'), in_use: false, used_by: [] }, ...l.images]
    }
  }, log) }, 202)
}

const REG_USER = /^[A-Za-z0-9_][A-Za-z0-9_.@+=/-]{0,254}$/
const REG_LABEL = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/

function regHost(s) {
  const input = String(s ?? '').trim()
  let h = input.toLowerCase()
  let plain = false
  if (h.startsWith('https://')) {
    h = h.slice(8)
  } else if (h.startsWith('http://')) {
    h = h.slice(7)
    plain = true
  } else if (h.includes('://')) {
    return [null, 'invalid_registry']
  }
  h = h.replace(/\/$/, '').replace(/\/v[12]$/, '')
  if (!h || h.length > 255 || /[/@?#[\] \t]/.test(h)) return [null, 'invalid_registry']
  let host = h
  let port = ''
  const i = h.lastIndexOf(':')
  if (i >= 0) {
    host = h.slice(0, i)
    port = h.slice(i + 1)
    if (!/^[1-9]\d{0,4}$/.test(port) || +port > 65535) return [null, 'invalid_registry']
  }
  let local = host === 'localhost'
  if (v4(host) !== null) local = host.startsWith('127.')
  else if (!local) {
    const labels = host.split('.')
    if (labels.some((l) => !REG_LABEL.test(l)) || (labels.length < 2 && !port)) return [null, 'invalid_registry']
  }
  if (plain && !local) return [null, 'registry_not_https']
  if (['docker.io', 'index.docker.io', 'registry-1.docker.io'].includes(host) && !port) return ['docker.io']
  return [h]
}
const hint = (secret) => (secret.length <= 8 ? '…' : '…' + secret.slice(-4))

function saveRegistry(id, b) {
  const l = G['api/docker/registries']
  if (!l) return unavailable()
  const regs = dockerList('api/docker/registries', 'registries')
  const old = id === null ? null : regs.find((r) => r.id === id)
  if (id !== null && !old) return fail(404, 'not_found')
  const [host, err] = regHost(b?.host)
  if (!host) return fail(400, err, String(b?.host ?? '').trim().slice(0, 80))
  const username = String(b?.username ?? '')
  const secret = String(b?.secret ?? '')
  if (!secret && old && host !== old.host) return fail(400, 'registry_secret_needed')
  if (!REG_USER.test(username)) return fail(400, 'invalid_registry_user', username.slice(0, 60))
  if ((!secret && !old) || secret.length > 4096 || [...secret].some((ch) => ch.charCodeAt(0) < 32 || ch.charCodeAt(0) === 127)) return fail(400, 'invalid_registry_secret')
  if (regs.some((r) => r.host === host && r !== old)) return fail(409, 'registry_exists', host)
  if (!old && regs.length >= (l.max || 20)) return fail(400, 'registry_limit', String(l.max || 20))
  // only the last characters of the secret are kept, as the panel shows them
  const r = old || { id: nextId(), created: now() }
  Object.assign(r, { host, username, secret: secret ? hint(secret) : r.secret })
  if (!old) regs.push(r)
  regs.sort((x, y) => bytes(x.host, y.host))
  return ok(clone(r), old ? 200 : 201)
}

// ---- the entry point ----

export async function handle(method, path, body) {
  await ready
  const [p, qs = ''] = path.split('?')
  const q = new URLSearchParams(qs)
  if (method === 'GET' || method === 'HEAD') return get(path, p, q)
  if (!S.signedIn && p !== 'api/auth/login') return fail(401, 'unauthorized')
  for (const [m, re] of BLOCKED) if (m === method && re.test(p)) return unavailable()
  for (const [m, re, fn] of ACTIONS) {
    if (m !== method) continue
    const x = re.exec(p)
    if (!x) continue
    try {
      return fn(x.slice(1), body, q)
    } catch (e) {
      // a request the sample data does not fit: never a broken page
      console.warn('demo:', method, p, e)
      return unavailable()
    }
  }
  const r = route(method, p)
  if (!r) return unavailable()
  const key = Object.keys(JOB_KINDS).find((k) => {
    const [km, kp] = k.split(' ')
    return km === method && new RegExp('^' + kp.replace(/[.]/g, '\\.').replace(/\{\w+\}/g, '[^/]+') + '$').test(p)
  })
  let jobKind = (key && JOB_KINDS[key]) || r.jobKind
  if (jobKind.endsWith('*')) jobKind = jobKind.slice(0, -1) + (r.params.action || r.params.app || r.params.id || '')
  const target = body?.target || body?.domain || body?.name || r.params.name || r.params.id || ''
  switch (r.kind) {
    case 'job':
      return ok(startJob(jobKind || 'update', String(target)), 202)
    case 'jobwrap':
      return ok({ job: startJob(jobKind || 'update', String(target)) }, 202)
    case 'created':
      return ok({ id: nextId(), ...(body || {}) }, 201)
    case 'empty':
      return { status: 204, body: null }
    default: {
      // a setting saved: the GET of the same address shows it
      if (method === 'PUT' && G[p] && body && typeof body === 'object' && !Array.isArray(body)) {
        G[p] = { ...G[p], ...body }
        return ok(G[p])
      }
      return ok()
    }
  }
}

export function signIn() {
  S.signedIn = true
}
