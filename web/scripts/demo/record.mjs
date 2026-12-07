#!/usr/bin/env node
// record.mjs: records the public demo's sample data from a seeded test panel
// (see seed.sh and RELEASING.md), cleans it and checks it.
//
//   node web/scripts/demo/record.mjs --url http://127.0.0.1:19961/dev/ --password-file pw.txt
//
// 1. Signs in and reads every GET route the interface uses, for every id it
//    needs (websites, databases, apps, jobs, files of the sample website…),
//    into a raw file kept OUTSIDE the repository (--raw, default
//    ../demo-raw.json next to the repository): it holds the test panel's
//    secrets.
// 2. sanitize.mjs (then present.mjs) turns it into web/src/demo/data/fixtures.json: documentation
//    addresses, the host name web-01, fake secrets, timestamps relative to
//    the recording.
// 3. check.mjs fails if a fixture still holds a private or server address,
//    "sandbox", a PEM block, a password hash or a long random token.
// It also writes web/src/demo/data/routes.json (what each POST/PUT/DELETE
// route of internal/api answers) and the App store logos.
//
// --from-raw FILE skips step 1 (re-cleans a raw recording).
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { sanitize } from './sanitize.mjs'
import { checkFixtures } from './check.mjs'
import { routeTable } from './routes.mjs'

const here = path.dirname(fileURLToPath(import.meta.url))
const web = path.resolve(here, '../..')
const repo = path.resolve(web, '..')
const dataDir = path.join(web, 'src/demo/data')

const args = Object.fromEntries(
  process.argv.slice(2).reduce((acc, a, i, all) => {
    if (a.startsWith('--')) acc.push([a.slice(2), all[i + 1] && !all[i + 1].startsWith('--') ? all[i + 1] : true])
    return acc
  }, []),
)
const rawFile = path.resolve(args.raw || path.join(repo, '..', 'demo-raw.json'))

async function record() {
  const base = String(args.url || '').replace(/\/?$/, '/')
  if (!/^https?:\/\//.test(base)) throw new Error('--url http://HOST:PORT/ENTRANCE/ is required')
  const password = (args['password-file'] ? fs.readFileSync(args['password-file'], 'utf8') : process.env.PANEL_PASSWORD || '').trim()
  if (!password) throw new Error('--password-file FILE (or PANEL_PASSWORD) is required')
  let cookie = ''
  async function call(method, p, body) {
    const headers = { 'X-Requested-With': 'panel' }
    if (cookie) headers.Cookie = cookie
    if (body !== undefined) headers['Content-Type'] = 'application/json'
    const res = await fetch(base + p, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) })
    const set = res.headers.getSetCookie?.() || []
    if (set.length) cookie = set.map((c) => c.split(';')[0]).join('; ')
    return res
  }
  const login = await call('POST', 'api/auth/login', { username: args.user || 'admin', password })
  if (!login.ok) throw new Error(`sign-in failed: HTTP ${login.status}`)

  const out = { meta: { recorded_at: new Date().toISOString(), url: 'redacted' }, get: {}, logos: {}, previews: {} }
  let n = 0
  async function get(p) {
    if (p in out.get) return out.get[p].body
    let res
    try {
      res = await call('GET', p)
    } catch (e) {
      console.warn(`  ${p}: ${e.message}`)
      return null
    }
    const text = await res.text()
    let body = text
    try {
      body = JSON.parse(text)
    } catch {
      // a text answer
    }
    out.get[p] = { status: res.status, body }
    n++
    if (res.status !== 200) console.log(`  ${res.status} ${p}`)
    return res.status === 200 ? body : null
  }
  const list = (v) => (Array.isArray(v) ? v : [])
  const enc = encodeURIComponent

  console.log('recording from', base)
  // Lists and settings that need no id.
  for (const p of [
    'api/auth/me', 'api/settings/api-keys', 'api/system/info', 'api/system/stats', 'api/audit', 'api/web/status',
    'api/sites', 'api/apps', 'api/apps/installed', 'api/settings/cloudflare', 'api/mail-relay', 'api/node-versions',
    'api/java-versions', 'api/java-versions?installed=1', 'api/settings/dns-providers', 'api/dns/zones', 'api/uptime',
    'api/import', 'api/wordpress', 'api/db/status', 'api/databases', 'api/db/engine', 'api/db/definers', 'api/db/slowlog',
    'api/db/deleted', 'api/redis', 'api/redis/access', 'api/redis/password', 'api/backups', 'api/backups/gdrive/connect',
    'api/cron', 'api/services', 'api/system/processes?sort=cpu', 'api/system/processes?sort=mem', 'api/system/processes?sort=pid',
    'api/system/ports', 'api/system/ssh-logins', 'api/daemons', 'api/security', 'api/security/ssh/keys', 'api/security/check',
    'api/security/fail2ban/web', 'api/security/country', 'api/security/forwards', 'api/malware/schedule', 'api/panel',
    'api/panel/update', 'api/features', 'api/software', 'api/setup', 'api/alerts', 'api/docker', 'api/docker/images',
    'api/docker/compose', 'api/docker/networks', 'api/docker/volumes', 'api/docker/volumes/sizes', 'api/docker/registries', 'api/jobs', 'api/jobs/summary', 'api/system/addresses', 'api/system/updates', 'api/system/swap',
    'api/system/time', 'api/system/timezones', 'api/system/network', 'api/system/cleanup', 'api/system/disk-usage',
    'api/memcached', 'api/postgres/status', 'api/postgres/databases', 'api/postgres/dumps', 'api/postgres/versions',
    'api/db/switch?to=mysql', 'api/db/switch?to=mariadb',
  ]) await get(p)
  for (const h of [1, 24, 168, 720, 2160]) await get(`api/system/history?hours=${h}`)

  const engine = out.get['api/db/engine']?.body
  for (const u of list(engine?.upgrades)) if (u.series) await get(`api/db/upgrade?series=${enc(u.series)}`)

  // Websites and everything each one's drawer reads.
  const sites = list(out.get['api/sites']?.body?.sites)
  for (const s of sites) {
    const b = `api/sites/${s.id}`
    for (const x of ['delete-info', 'sftp', 'nginx', 'firewall', 'scan', 'country', 'filelock', 'dns-provider', 'domain-expiry', 'monitor', 'php-slowlog', 'git', 'protect', 'redirects']) await get(`${b}/${x}`)
    for (const d of [1, 7, 14, 30]) await get(`${b}/stats?days=${d}`)
    for (const k of ['access', 'error', 'php', 'slow']) await get(`${b}/logs?type=${k}&lines=${k === 'slow' ? 1000 : 300}`)
    if (s.app_command || s.proxy_port || s.docker || s.app) await get(`${b}/app/logs`)
  }
  for (const p of list(out.get['api/web/status']?.body?.php)) if (p.version) await get(`api/php/${enc(p.version)}`)

  // Apps: installed instances, their credentials and logs; the catalog's logos.
  for (const a of list(out.get['api/apps/installed']?.body?.installed)) {
    if (a.name) {
      await get(`api/apps/installed/${enc(a.name)}/credentials`)
      await get(`api/apps/installed/${enc(a.name)}/logs`)
    }
    if (a.site_id) await get(`api/sites/${a.site_id}/app/logs`)
  }
  for (const a of list(out.get['api/apps']?.body?.apps)) {
    if (!a.logo || a.logo in out.logos) continue
    const res = await call('GET', `api/apps/logos/${enc(a.logo)}`)
    if (!res.ok) continue
    const type = res.headers.get('content-type') || ''
    out.logos[a.logo] = { type, data: Buffer.from(await res.arrayBuffer()).toString('base64') }
  }

  // WordPress.
  for (const w of list(out.get['api/wordpress']?.body?.sites)) {
    const id = w.site_id ?? w.id
    for (const x of ['', '/admins', '/push', '/integrity', '/extensions']) await get(`api/wordpress/${id}${x}`)
  }

  // Databases.
  for (const d of list(out.get['api/databases']?.body?.databases)) {
    for (const x of ['credentials', 'remote', 'tables']) await get(`api/databases/${d.id}/${x}`)
  }
  for (const d of list(out.get['api/postgres/databases']?.body?.databases)) {
    for (const x of ['credentials', 'remote', 'tables']) await get(`api/postgres/databases/${d.id}/${x}`)
  }
  for (const a of list(out.get['api/redis/access']?.body?.accesses)) await get(`api/redis/access/${a.id}`)
  const accesses = list(out.get['api/redis/access']?.body?.accesses)
  for (const db of [0, ...new Set(accesses.map((a) => a.db))]) {
    const keys = await get(`api/redis/keys?${new URLSearchParams({ db: String(db), pattern: '*', cursor: '0' })}`)
    for (const k of list(keys?.keys).slice(0, 20)) await get(`api/redis/key?${new URLSearchParams({ db: String(db), key: k.id })}`)
  }

  // DNS.
  for (const z of list(out.get['api/dns/zones']?.body?.zones)) await get(`api/dns/zones/${enc(z.id)}/records`)

  // Programs, cron, services, Docker.
  for (const d of list(out.get['api/daemons']?.body?.daemons)) await get(`api/daemons/${d.id}/logs`)
  for (const c of list(out.get['api/cron']?.body?.jobs)) await get(`api/cron/${c.id}/log`)
  for (const s of list(out.get['api/services']?.body?.services)) if (s.installed !== false && s.name) await get(`api/services/${enc(s.name)}/logs`)
  for (const c of list(out.get['api/docker']?.body?.containers)) await get(`api/docker/containers/${enc(c.name || c.id)}/logs`)
  for (const p of list(out.get['api/docker/compose']?.body?.projects)) {
    await get(`api/docker/compose/${enc(p.name)}`)
    await get(`api/docker/compose/${enc(p.name)}/logs`)
  }

  // Jobs, with their logs.
  for (const j of list(out.get['api/jobs']?.body?.jobs)) await get(`api/jobs/${enc(j.id)}`)

  // Files: the websites' folders, a few levels deep, and the text of the
  // sample website's small files. WordPress's own folders are listed but
  // not opened.
  const skip = /\/(wp-admin|wp-includes|node_modules|vendor|\.git|cache|languages|upgrade)$/
  const queue = [['/var/www', 0]]
  let dirs = 0
  while (queue.length && dirs < 120) {
    const [dir, depth] = queue.shift()
    const l = await get(`api/files?path=${enc(dir)}`)
    dirs++
    if (!l) continue
    await get(`api/files/trash?path=${enc(dir)}`)
    for (const e of list(l.entries)) {
      const p = `${dir === '/' ? '' : dir}/${e.name}`
      if (e.dir || e.is_dir || e.type === 'dir') {
        if (depth < 5 && !skip.test(p)) queue.push([p, depth + 1])
      } else if (/^\/var\/www\/example\.com\//.test(p) && e.size < 200000 && /\.(png|jpe?g|gif|webp)$/i.test(e.name)) {
        const res = await call('GET', `api/files/preview?path=${enc(p)}`)
        if (res.ok) out.previews[p] = { type: res.headers.get('content-type') || '', data: Buffer.from(await res.arrayBuffer()).toString('base64') }
      } else if (/^\/var\/www\/(example\.com|docs\.example\.com)\//.test(p) && e.size < 20000 && /\.(php|html?|css|js|txt|json|md|xml|svg)$|^robots\.txt$/.test(e.name)) {
        await get(`api/files/content?path=${enc(p)}`)
      }
    }
  }
  console.log(`recorded ${n} answers, ${Object.keys(out.logos).length} logos, ${Object.keys(out.previews).length} pictures, ${dirs} folders`)
  return out
}

let raw
if (args['from-raw']) {
  raw = JSON.parse(fs.readFileSync(args['from-raw'], 'utf8'))
} else {
  raw = await record()
  fs.writeFileSync(rawFile, JSON.stringify(raw))
  console.log('raw recording (secrets inside, keep it private):', rawFile)
}

fs.mkdirSync(path.join(dataDir, 'logos'), { recursive: true })
const fixtures = sanitize(raw)
fs.writeFileSync(path.join(dataDir, 'fixtures.json'), JSON.stringify(fixtures))
for (const f of fs.readdirSync(path.join(dataDir, 'logos'))) fs.rmSync(path.join(dataDir, 'logos', f))
// Only the logos the interface doesn't carry itself (src/assets/logos):
// apps a newer catalog added.
let ownLogos = 0
for (const [key, { type, data }] of Object.entries(raw.logos || {})) {
  if (fs.existsSync(path.join(web, 'src/assets/logos', `${key}.svg`))) {
    ownLogos++
    continue
  }
  const ext = /svg/.test(type) ? 'svg' : /png/.test(type) ? 'png' : /webp/.test(type) ? 'webp' : null
  if (ext && /^[a-z0-9._-]+$/i.test(key)) fs.writeFileSync(path.join(dataDir, 'logos', `${key}.${ext}`), Buffer.from(data, 'base64'))
}
console.log(`logos: ${Object.keys(raw.logos || {}).length - ownLogos} kept, ${ownLogos} already in the interface`)
// The pictures of the sample website (the files page previews them).
fs.mkdirSync(path.join(dataDir, 'previews'), { recursive: true })
for (const f of fs.readdirSync(path.join(dataDir, 'previews'))) fs.rmSync(path.join(dataDir, 'previews', f))
const previews = {}
Object.entries(raw.previews || {}).forEach(([p, { type, data }], i) => {
  const ext = /png/.test(type) ? 'png' : /jpe?g/.test(type) ? 'jpg' : /gif/.test(type) ? 'gif' : /webp/.test(type) ? 'webp' : null
  if (!ext) return
  fs.writeFileSync(path.join(dataDir, 'previews', `${i + 1}.${ext}`), Buffer.from(data, 'base64'))
  previews[p] = `${i + 1}.${ext}`
})
fs.writeFileSync(path.join(dataDir, 'previews.json'), JSON.stringify(previews))
fs.writeFileSync(path.join(dataDir, 'routes.json'), JSON.stringify(routeTable(path.join(repo, 'internal/api')), null, 0))
const problems = checkFixtures(path.join(dataDir, 'fixtures.json'))
if (problems.length) {
  console.error(`check: ${problems.length} problem(s)`)
  for (const p of problems.slice(0, 50)) console.error('  ' + p)
  process.exit(1)
}
console.log(`check: clean. fixtures: ${(fs.statSync(path.join(dataDir, 'fixtures.json')).size / 1024).toFixed(0)} kB`)
