// sanitize.mjs: turns a raw recording of the test panel (record.mjs) into
// the demo's fixtures. Nothing of the test server may remain:
//   - addresses: the server's own become 203.0.113.10, the administrator's
//     198.51.100.200, every other non-documentation IPv4 a 198.51.100.x and
//     every IPv6 outside 2001:db8::/32 a 2001:db8:: address;
//   - the host name ("sandbox") becomes web-01, the test layout's paths and
//     unit names those of a real install;
//   - passwords, tokens, keys, hashes and PEM blocks become fakes, and so does
//     any string that looks like a random token (check.mjs's own test);
//   - the test server's kernel becomes a plain Ubuntu one.
// Timestamps stay as recorded: the demo moves them to "now" when it loads.
import net from 'node:net'
import { IPV4, IPV6, allowedIPv4, allowedIPv6, randomToken, DOCKER_POOL, FORBIDDEN_DIGITS } from './check.mjs'
import { present } from './present.mjs'

const SERVER4 = '203.0.113.10'
const ADMIN4 = '198.51.100.200'
const SECRET_KEY = /^(password|pass|passwd|secret|token|api_?key|private_?key|secret_?key|access_?key|admin_?token|auth_?hash|totp_?secret|salt|webhook_secret|root_password|db_password|session|cookie|ticket)$/i

// Docker's networks (Docker → Networks) keep private addresses of Docker's
// own pool, 172.16.0.0/12, which every Docker host uses: a page of
// documentation addresses would not look like Docker. They are numbered
// again the way a fresh Docker host numbers them (the default bridge
// 172.17.0.0/16, the next networks 172.18.0.0/16, 172.19.0.0/16… by age),
// so nothing of the test machine's numbering remains; a subnet that is not
// a /16 (one the administrator chose, as the seed's 172.30.0.0/24) stays.
// Any other address in these fields gets the usual replacement. check.mjs
// allows Docker's pool in these fields of this answer only.
function dockerAddresses(rawBody, body) {
  const nets = rawBody?.networks
  if (!Array.isArray(nets) || !Array.isArray(body?.networks) || nets.length !== body.networks.length) return
  const pool = (s) => typeof s === 'string' && DOCKER_POOL.test(s.split('/')[0])
  const second = (s) => Number(s.split('.')[1])
  // the /16 networks, the default bridge first, then by age
  const auto = nets
    .filter((n) => (n.subnets || []).some((s) => pool(s) && s.endsWith('/16')))
    .sort((a, b) => (b.name === 'bridge') - (a.name === 'bridge') || String(a.created || '').localeCompare(String(b.created || '')) || a.name.localeCompare(b.name))
  const kept = new Set(nets.flatMap((n) => (n.subnets || []).filter((s) => pool(s) && !s.endsWith('/16')).map(second)))
  const map = new Map() // second byte of a recorded /16 -> the new one
  let next = 17
  for (const n of auto) {
    for (const s of n.subnets.filter((x) => pool(x) && x.endsWith('/16'))) {
      if (map.has(second(s))) continue
      while (kept.has(next)) next++
      map.set(second(s), next++)
    }
  }
  const addr = (a) => {
    if (!pool(a)) return null
    const [ip, bits] = a.split('/')
    const p = ip.split('.')
    if (map.has(Number(p[1]))) p[1] = String(map.get(Number(p[1])))
    else if (!kept.has(Number(p[1]))) return null
    return p.join('.') + (bits ? '/' + bits : '')
  }
  nets.forEach((n, i) => {
    const out = body.networks[i]
    for (const f of ['subnets', 'gateways']) (n[f] || []).forEach((a, j) => { const x = addr(a); if (x) out[f][j] = x })
    ;(n.containers || []).forEach((c, j) => { const x = addr(c.ip || ''); if (x && out.containers?.[j]) out.containers[j].ip = x })
  })
}

export function sanitize(raw) {
  const map4 = new Map()
  const map6 = new Map()
  const tokens = new Map()
  let n4 = 210
  let n6 = 0x100
  let nt = 0
  const info = raw.get['api/system/info']?.body || {}
  const kernel = info.kernel || ''
  // The server's own addresses, as the panel saw them.
  for (const a of raw.get['api/system/addresses']?.body?.addresses || []) {
    if (/^172\.17\./.test(a) || /^192\.0\.2\./.test(a)) map4.set(a, SERVER4)
  }
  // The recording machine's own public addresses, if the panel showed them:
  // DEMO_HOST_ADDRESSES="a.b.c.d,…" (kept out of the repository).
  for (const a of (process.env.DEMO_HOST_ADDRESSES || '').split(',').map((x) => x.trim()).filter(Boolean)) map4.set(a, SERVER4)
  map4.set('172.17.0.1', ADMIN4) // the Docker host: every request came from there

  function ip4(a) {
    if (allowedIPv4(a)) return a
    if (!map4.has(a)) map4.set(a, `198.51.100.${n4++}`)
    return map4.get(a)
  }
  function ip6(a) {
    if (allowedIPv6(a)) return a
    if (!map6.has(a)) map6.set(a, `2001:db8::${(n6++).toString(16)}`)
    return map6.get(a)
  }
  // fakeToken keeps the length and the kind (hex or not) of a random token
  function fakeToken(t) {
    if (!tokens.has(t)) {
      const id = String(++nt)
      const hex = /^[0-9a-f]+$/i.test(t)
      const base = hex ? 'c0ffee' : 'demo'
      const fill = Math.max(0, t.length - base.length - id.length)
      tokens.set(t, (base + '0'.repeat(fill) + id).slice(0, Math.max(t.length, base.length + id.length)))
    }
    return tokens.get(t)
  }

  function str(s, key = '') {
    if (typeof s !== 'string' || !s) return s
    // Version numbers look like addresses ("4.1.0.4"): leave them.
    if (/version|^tag$/i.test(key) && /^v?\d+(\.\d+)+([-+.~\w]*)$/.test(s)) return s
    let out = s
      .replace(/-----BEGIN ([A-Z ]+)-----[\s\S]*?-----END \1-----/g, '(removed in the demo)')
      .replace(/-----BEGIN [A-Z ]*-----[\s\S]*/g, '(removed in the demo)')
      .replace(/\$(2[aby])\$\d\d\$[./A-Za-z0-9]{53}/g, '(hash removed in the demo)')
      .replace(/\$(argon2(id|i|d)|[156y]|7)\$[^\s"']+/g, '(hash removed in the demo)')
      .replace(/\/root\/panel-test-bin/g, '/usr/local/bin/nefo')
      .replace(/root\/panel-test-bin/g, 'usr/local/bin/nefo')
      .replace(/panel-test-bin/g, 'nefo')
      .replace(/\/root\/paneltest\/config\.json/g, '/etc/nefo/config.json')
      .replace(/\/root\/paneltest/g, '/var/lib/nefo')
      .replace(/root\/paneltest/g, 'var/lib/nefo')
      .replace(/paneltest/g, 'nefo')
      .replace(/panel-sandbox[\w:.-]*/g, 'web-01')
      .replace(/sandbox/g, 'web-01')
      .replace(/Sandbox/g, 'Web-01')
      .replace(/SANDBOX/g, 'WEB-01')
    if (kernel && kernel !== '6.8.0-90-generic') out = out.split(kernel).join('6.8.0-90-generic')
    out = out.replace(IPV4, (m, a) => (net.isIPv4(a) ? ip4(a) : m))
    out = out.replace(IPV6, (m, a) => (net.isIPv6(a) ? ip6(a) : m))
    out = out.replace(/[A-Za-z0-9+_=-]{20,}/g, (m) => {
      if (!randomToken(m)) return m
      // replace only the random parts of a token such as "server_uid=…"
      return m.replace(/[A-Za-z0-9+]{20,}/g, (p) => (randomToken(p) ? fakeToken(p) : p))
    })
    return out
  }

  function secret(key, v) {
    if (typeof v !== 'string' || v.length < 6 || !SECRET_KEY.test(key)) return null
    if (/^[•*·…]+/.test(v) || /^…/.test(v)) return null // already masked by the panel
    if (/password|pass/i.test(key)) return 'demo-password-1'
    return 'demo-' + key.toLowerCase().replace(/[^a-z]+/g, '-') + '-0001'
  }

  function value(v, key = '') {
    if (typeof v === 'string') return secret(key, v) ?? str(v, key)
    if (Array.isArray(v)) return v.map((x) => value(x, key))
    if (v && typeof v === 'object') {
      const o = {}
      for (const [k, x] of Object.entries(v)) o[str(k)] = value(x, k)
      return o
    }
    // Measurements: three digits are plenty, and the fixtures half as big.
    if (typeof v === 'number' && !Number.isInteger(v)) {
      const a = Math.abs(v)
      return a >= 1000 ? Math.round(v) : a >= 1 ? Math.round(v * 100) / 100 : Math.round(v * 10000) / 10000
    }
    return v
  }

  const get = {}
  for (const [path, rec] of Object.entries(raw.get)) {
    // Trash lists of folders other than a website's own: the demo answers
    // them with an empty trash.
    if (/^api\/files\/trash\?path=/.test(path) && !/^api\/files\/trash\?path=%2Fvar%2Fwww(%2F[^%]+)?$/.test(path)) continue
    const body = value(rec.body)
    if (path === 'api/docker/networks') dockerAddresses(rec.body, body)
    // Access logs: the last 120 lines show the page as well as 300.
    if (/^api\/sites\/\d+\/logs\?type=access/.test(path) && typeof body?.log === 'string') body.log = body.log.split('\n').slice(-121).join('\n')
    get[str(path)] = { status: rec.status, body }
  }

  // The server's addresses: one IPv4 address and one IPv6 address.
  const addr = get['api/system/addresses']
  if (addr?.body) {
    addr.body.addresses = [SERVER4, '2001:db8::10']
    addr.body.primary = SERVER4
    addr.body.primary6 = '2001:db8::10'
  }

  // The logs of finished jobs, by kind: the demo's own jobs show them.
  const joblogs = {}
  for (const [path, rec] of Object.entries(get)) {
    const j = /^api\/jobs\/[^/]+$/.test(path) && !/summary$/.test(path) ? rec.body : null
    if (j?.kind && j.status === 'succeeded' && Array.isArray(j.log) && j.log.length && j.log.length <= 60) joblogs[j.kind] = { target: j.target, log: j.log }
  }

  return avoidForbidden({
    meta: { recorded_at: raw.meta.recorded_at, panel_version: info.panel_version || '' },
    get: present(get, raw.meta.recorded_at),
    joblogs,
  })
}

// avoidForbidden moves by one every number, and every run of digits in a
// text, that holds one of DEMO_FORBIDDEN's numbers (a real panel's port, say):
// a byte count, a measure or a time one off says nothing, and the fixtures
// never hold that number, even by chance.
export function avoidForbidden(data) {
  if (!FORBIDDEN_DIGITS.length) return data
  const bad = (s) => FORBIDDEN_DIGITS.some((f) => s.includes(f))
  const num = (v) => {
    while (bad(String(v))) v += 1
    return v
  }
  const digits = (run) => {
    let n = BigInt(run)
    let s = run
    while (bad(s)) s = (++n).toString().padStart(run.length, '0')
    return s
  }
  const walk = (v) => {
    if (typeof v === 'number') return num(v)
    if (typeof v === 'string') return bad(v) ? v.replace(/\d+/g, (run) => (bad(run) ? digits(run) : run)) : v
    if (Array.isArray(v)) return v.map(walk)
    if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([k, x]) => [walk(k), walk(x)]))
    return v
  }
  return walk(data)
}
