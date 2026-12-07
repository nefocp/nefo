// present.mjs: after sanitize.mjs, makes the recorded sample look like an
// ordinary small VPS rather than the throwaway test container it came from:
//   - 2 vCPU, 2 GB of RAM (the small VPS Nefo is made for) and a 1 GB swap file instead of a 1000 MB memory
//     limit, and the App store's resource checks done again against that;
//   - the root file system is /dev/vda1 (ext4), not the container's overlay;
//   - a week of resource history drawn from a smooth day/night pattern (the
//     recorder's own minutes, with the seed's jobs running, were spikes);
//   - websites, databases and backups made over the past months, not in the
//     minute the seed ran, and backups of a realistic size;
//   - processes started at boot, not when the container started.
// Every value here is made up; the fixtures say "sample data" in the demo bar.

const GiB = 1024 ** 3
const MiB = 1024 ** 2
const RAM = 2 * GiB
const SWAP = 1 * GiB
const RAM_MB = 2048
const AVAIL_MB = 1060

// rnd is a repeatable 0..1 from a string or a number
function rnd(seed) {
  let h = 2166136261
  for (const c of String(seed)) h = Math.imul(h ^ c.charCodeAt(0), 16777619)
  h ^= h >>> 13
  h = Math.imul(h, 0x5bd1e995)
  return ((h ^ (h >>> 15)) >>> 0) / 4294967296
}
const round = (v, d = 2) => Math.round(v * 10 ** d) / 10 ** d
const iso = (ms) => new Date(ms).toISOString().replace(/\.\d+Z$/, 'Z')

export function present(get, recordedAt) {
  const rec = Date.parse(recordedAt)
  const body = (p) => get[p]?.body
  const info = body('api/system/info')
  const uptime = info?.uptime_seconds || 12 * 86400

  // ---- memory and swap ----
  const st = body('api/system/stats')
  if (st) {
    Object.assign(st, { cpu_percent: 11.4, mem_total: RAM, mem_used: Math.round(RAM * 0.46), mem_limited: false, swap_total: SWAP, swap_used: 48 * MiB, load1: 0.32, load5: 0.28, load15: 0.25 })
  }
  const sw = body('api/system/swap')
  if (sw) {
    sw.devices = [{ path: '/swapfile', type: 'file', size_kb: SWAP / 1024 - 4, used_kb: 49152, priority: -2, panel: false }]
    Object.assign(sw, { total_kb: SWAP / 1024 - 4, free_kb: SWAP / 1024 - 4 - 49152, mem_total_kb: RAM / 1024, mem_available_kb: AVAIL_MB * 1024 })
  }

  // ---- the App store's checks, against 2 GB ----
  const MEM_CODES = new Set(['app_needs_ram', 'app_ram_below_recommended', 'app_low_available_memory', 'app_memory_overcommit'])
  for (const a of body('api/apps')?.apps || []) {
    const c = a.check
    if (!c) continue
    const r = a.resources || {}
    c.refusals = (c.refusals || []).filter((x) => !MEM_CODES.has(x.code))
    c.warnings = (c.warnings || []).filter((x) => !MEM_CODES.has(x.code))
    if (r.min_ram_mb > RAM_MB) c.refusals.push({ code: 'app_needs_ram', detail: `${r.min_ram_mb} MB / ${RAM_MB} MB` })
    else if (r.recommended_ram_mb > RAM_MB) c.warnings.push({ code: 'app_ram_below_recommended', detail: `${r.recommended_ram_mb} MB / ${RAM_MB} MB` })
    if ((c.memory_limit_mb || 0) > AVAIL_MB) c.warnings.push({ code: 'app_low_available_memory', detail: `${c.memory_limit_mb} MB / ${AVAIL_MB} MB` })
  }

  // ---- the disk ----
  const du = body('api/system/disk-usage')
  for (const fs of [...(du?.filesystems || []), ...(du?.scan?.filesystems || [])]) {
    if (fs.device === 'overlay') fs.device = '/dev/vda1'
    if (fs.type === 'overlay') fs.type = 'ext4'
  }

  // ---- resource history: a smooth week ----
  for (const [p, rec2] of Object.entries(get)) {
    if (!/^api\/system\/history\?/.test(p) || !Array.isArray(rec2.body?.points)) continue
    for (const pt of rec2.body.points) {
      const t = Date.parse(pt.t)
      const hour = new Date(t).getUTCHours() + new Date(t).getUTCMinutes() / 60
      const day = Math.sin(((hour - 9) / 24) * 2 * Math.PI) // highest in the afternoon
      const n = (k) => rnd(`${pt.t}${k}`) - 0.5
      const backup = hour >= 3 && hour < 3.4 ? 1 : 0 // the nightly backups
      const cpu = Math.max(1.5, 13 + 8 * day + 5 * n('c') + 28 * backup)
      const set = (k, v) => k in pt && (pt[k] = v)
      set('cpu', round(cpu))
      set('mem', round(45 + 4 * day + 2 * n('m') + 6 * backup))
      set('disk', round(34.6 + ((t - (rec - 7 * 86400e3)) / (7 * 86400e3)) * 0.5, 2))
      set('load1', round((cpu / 100) * 2 * (0.9 + 0.3 * n('l'))))
      const web = Math.max(0.15, 1 + 0.75 * day + 0.3 * n('w'))
      set('rx', Math.round(46000 * web))
      set('tx', Math.round(210000 * web))
      set('rd', Math.round(30000 * (1 + n('r')) + 4e6 * backup))
      set('wr', Math.round(120000 * (1 + 0.6 * n('x')) + 2e6 * backup))
      set('rio', round(4 + 3 * n('ri') + 120 * backup))
      set('wio', round(18 + 8 * n('wi') + 60 * backup))
      set('iowait', round(Math.max(0, 0.4 + 0.3 * n('io') + 3 * backup)))
      set('swap', Math.round(48 * MiB + 8 * MiB * n('s')))
      set('swap_total', SWAP)
    }
  }

  // ---- the sample's age ----
  const DAY = 86400e3
  const ageOf = (i, days) => iso(rec - days * DAY - Math.round(rnd(i) * 6) * 3600e3)
  const siteAge = { 1: 214, 2: 187, 3: 133, 4: 96, 5: 61, 6: 12, 7: 5 }
  for (const s of body('api/sites')?.sites || []) if (siteAge[s.id]) s.created_at = ageOf(`s${s.id}`, siteAge[s.id])
  for (const d of body('api/databases')?.databases || []) d.created_at = ageOf(`d${d.id}`, { 1: 187, 2: 133, 3: 40 }[d.id] || 20)
  for (const d of body('api/daemons')?.daemons || []) d.created_at = ageOf(`p${d.id}`, 70)

  // backups: last night's scheduled runs, of plausible sizes
  const bk = body('api/backups')
  if (bk?.backups) {
    const night = new Date(rec)
    night.setUTCHours(3, 0, 0, 0)
    if (night.getTime() > rec) night.setTime(night.getTime() - DAY)
    const size = { site: [8, 60], database: [0.3, 3], panel: [0.08, 0.2] }
    bk.backups.forEach((b, i) => {
      const [lo, hi] = size[b.kind] || [1, 5]
      if (b.size < lo * MiB) b.size = Math.round((lo + (hi - lo) * rnd(b.name)) * MiB)
      const when = night.getTime() + (bk.backups.length - 1 - i) * 47e3 - (b.kind === 'panel' ? DAY : 0)
      const stamp = iso(when).replace(/[-:]/g, '').replace('T', '-').slice(0, 15)
      b.name = b.name.replace(/_\d{8}-\d{6}\./, `_${stamp}.`)
      b.created_at = iso(when)
      if (b.kind !== 'panel') b.scheduled = true
    })
  }

  // services and Redis: running since the boot
  const boot = rec - uptime * 1000
  for (const x of body('api/services')?.services || []) if (x.since && Date.parse(x.since) > boot) x.since = iso(boot + Math.round(rnd(x.name) * 40e3))
  const redis = body('api/redis')
  if (redis?.uptime && redis.uptime < uptime) redis.uptime = uptime - 35

  // A real install serves the panel over HTTPS on a random port and has the
  // kernel's port filter; the test container ran with --dev and without BPF.
  const panel = body('api/panel')
  const PORTS = { 8080: 28734, 8081: 28735 }
  if (panel) Object.assign(panel, { port: PORTS[8080], tools_port: PORTS[8081] })
  for (const x of body('api/system/ports')?.listeners || body('api/system/ports')?.ports || []) if (PORTS[x.port]) x.port = PORTS[x.port]
  for (const r of body('api/security')?.firewall?.rules || []) r.to = String(r.to).replace(/^(808[01])(?=\/|$| )/, (m) => PORTS[m])
  const gp = body('api/security/country')?.guard_ports
  if (gp) for (const k of Object.keys(gp)) if (PORTS[gp[k]]) gp[k] = PORTS[gp[k]]
  const dm = body('api/daemons')
  if (dm && 'bind_filter' in dm) dm.bind_filter = true
  const sc = body('api/security/check')
  if (sc?.report?.findings) {
    const gone = { panel_http: 'panel_https', bind_filter_off: 'site_ports', unpriv_ports: 'unprivileged_ports' }
    sc.report.findings = sc.report.findings.filter((f) => !gone[f.check])
    sc.report.passed = [...new Set([...(sc.report.passed || []), ...Object.values(gone)])]
    const n = { critical: 0, warning: 0, info: 0 }
    for (const f of sc.report.findings) if (!f.accepted && f.severity in n) n[f.severity]++
    sc.counts = { ...sc.counts, ...n }
  }

  // Docker: containers up since the boot, images by name (the digest the
  // sanitizer replaced reads oddly)
  const days = Math.floor(uptime / 86400)
  for (const c of body('api/docker')?.containers || []) {
    if (typeof c.image === 'string') c.image = c.image.replace(/@sha256:\w+$/, '')
    // "Up 5 minutes", "Up About a minute", "Up Less than a second (healthy)"
    const up = /^Up (?:\d+|About an?|Less than a) (?:seconds?|minutes?|hours?)( \(\w+\))?$/.exec(c.status || '')
    if (up) c.status = `Up ${days} days${up[1] || ''}`
  }

  // System updates: a check made this morning, a few pending
  const upd = body('api/system/updates')
  if (upd && !upd.checked_at) {
    upd.checked_at = iso(rec - 2.5 * 3600e3)
    upd.packages = [
      { name: 'curl', current: '8.5.0-2ubuntu10.6', version: '8.5.0-2ubuntu10.7', origin: 'noble-security', security: true },
      { name: 'libcurl4t64', current: '8.5.0-2ubuntu10.6', version: '8.5.0-2ubuntu10.7', origin: 'noble-security', security: true },
      { name: 'libssl3t64', current: '3.0.13-0ubuntu3.6', version: '3.0.13-0ubuntu3.7', origin: 'noble-security', security: true },
      { name: 'openssl', current: '3.0.13-0ubuntu3.6', version: '3.0.13-0ubuntu3.7', origin: 'noble-security', security: true },
      { name: 'tzdata', current: '2025b-0ubuntu0.24.04.1', version: '2026a-0ubuntu0.24.04', origin: 'noble-updates', security: false },
    ]
    upd.security = 4
    // the security check says so too, as it would after that check
    const f = sc?.report?.findings || []
    const i = f.findIndex((x) => x.check === 'os_updates_unknown')
    if (i >= 0) {
      f[i] = { ...f[i], id: 'os_security_updates', check: 'os_security_updates', severity: 'warning', params: { n: '4' } }
      const n = { critical: 0, warning: 0, info: 0 }
      for (const x of f) if (!x.accepted && x.severity in n) n[x.severity]++
      sc.counts = { ...sc.counts, ...n }
    }
  }

  // processes: the services started at boot
  for (const [p, r] of Object.entries(get)) {
    if (!/^api\/system\/processes/.test(p) || !Array.isArray(r.body?.processes)) continue
    const max = Math.max(...r.body.processes.map((x) => x.elapsed || 0))
    for (const x of r.body.processes) if (x.elapsed > max - 300) x.elapsed += uptime - max
  }
  return get
}
