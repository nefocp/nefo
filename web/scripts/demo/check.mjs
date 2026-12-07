#!/usr/bin/env node
// check.mjs: fails when the demo's fixtures hold something from the test
// server: a private, loopback-free or server address (anything but the
// documentation ranges), "sandbox", a PEM block, a password hash or a long
// random token. Used by record.mjs; also on its own:
//   node web/scripts/demo/check.mjs [web/src/demo/data/fixtures.json]
import fs from 'node:fs'
import net from 'node:net'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

// Addresses a fixture may hold: the documentation ranges (RFC 5737, 3849),
// loopback, "any" and netmasks.
export function allowedIPv4(a) {
  return /^(192\.0\.2|198\.51\.100|203\.0\.113)\.\d+$/.test(a) || /^127\./.test(a) || a === '0.0.0.0' || /^255\.255\.\d+\.\d+$/.test(a)
}
// Docker's own address pool, which the Docker page's networks show
// (sanitize.mjs numbers them as a fresh Docker host does): allowed in those
// fields of api/docker/networks only.
export const DOCKER_POOL = /^172\.(1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3}$/
const DOCKER_NET_FIELD = /^\$\.get\.api\/docker\/networks\.body\.networks\[\d+\]\.(subnets\[\d+\]|gateways\[\d+\]|containers\[\d+\]\.ip)$/
export function allowedIPv6(a) {
  const x = a.toLowerCase()
  return /^2001:db8(:|$)/.test(x) || x === '::1' || x === '::'
}

// entropy in bits per character
export function entropy(s) {
  const f = {}
  for (const c of s) f[c] = (f[c] || 0) + 1
  let e = 0
  for (const c in f) {
    const p = f[c] / s.length
    e -= p * Math.log2(p)
  }
  return e
}

// A run of 20+ letters and digits (base64, hex, tokens) that looks random.
// Words joined by - _ = +, file names, base64 of plain text (Redis key ids)
// and the demo's own fakes (which spell "demo", "example", "sample",
// "fake" or "c0ffee") do not.
export function randomToken(s) {
  if (s.length < 20 || /demo|example|sample|fake|c0ffee/i.test(s)) return false
  return s.split(/[-_=+]/).some(randomPart)
}
function randomPart(p) {
  if (p.length < 20 || !/\d/.test(p) || !/[a-zA-Z]/.test(p) || base64Text(p)) return false
  return entropy(p) > (/^[0-9a-f]+$/i.test(p) ? 3.0 : 3.5)
}
// base64Text: p decodes to printable text (an id made from a name)
function base64Text(p) {
  if (!/^[A-Za-z0-9+/]+$/.test(p)) return false
  const b = Buffer.from(p, 'base64')
  if (b.length < 8) return false
  let printable = 0
  for (const c of b) if (c >= 32 && c < 127) printable++
  return printable / b.length > 0.97
}

export const IPV4 = /(?<![\w./:-])(\d{1,3}(?:\.\d{1,3}){3})(?![\w.])/g
export const IPV6 = /(?<![\w:.])([0-9a-fA-F]{0,4}(?::[0-9a-fA-F]{0,4}){2,7})(?![\w:])/g
const TOKEN = /[A-Za-z0-9+_=-]{20,}/g
const FORBIDDEN = (process.env.DEMO_FORBIDDEN || '').split(',').map((x) => x.trim()).filter(Boolean)
// The numbers among them (a port, ":1234" or "1234") must not appear in a
// longer number either: sanitize.mjs moves such numbers by one.
export const FORBIDDEN_DIGITS = FORBIDDEN.map((f) => f.replace(/^:/, '')).filter((f) => /^\d{3,}$/.test(f))

// problems lists what is wrong in one string (the value of key).
export function problemsIn(s, key = '', where = '') {
  const out = []
  if (/version|^tag$/i.test(key) && /^v?\d+(\.\d+)+([-+.~\w]*)$/.test(s)) return out
  const docker = DOCKER_NET_FIELD.test(where) && /^[\d./]+$/.test(s)
  for (const m of s.matchAll(IPV4)) if (net.isIPv4(m[1]) && !allowedIPv4(m[1]) && !(docker && DOCKER_POOL.test(m[1]))) out.push(`address ${m[1]}`)
  for (const m of s.matchAll(IPV6)) if (net.isIPv6(m[1]) && !allowedIPv6(m[1])) out.push(`address ${m[1]}`)
  if (/sandbox/i.test(s)) out.push('"sandbox"')
  // Strings that must never appear, given at run time so they stay out of
  // the repository: DEMO_FORBIDDEN="host:port,…".
  for (const f of FORBIDDEN) if (s.includes(f)) out.push(`a forbidden string (${f.slice(0, 4)}…)`)
  for (const f of FORBIDDEN_DIGITS) if (s.includes(f)) out.push(`a forbidden number (${f.slice(0, 2)}…)`)
  if (/-----BEGIN [A-Z ]*-----/.test(s)) out.push('a PEM block')
  if (/\$(2[aby]|argon2(id|i|d)|[156y]|7)\$/.test(s)) out.push('a password hash')
  for (const m of s.matchAll(TOKEN)) if (randomToken(m[0])) out.push(`a random token ${m[0].slice(0, 12)}…`)
  return out
}

export function checkFixtures(file) {
  const data = JSON.parse(fs.readFileSync(file, 'utf8'))
  delete data.logos // pictures (base64), checked as files by the build
  const found = []
  function walk(v, where, key = '') {
    if (typeof v === 'string') {
      for (const p of problemsIn(v, key, where)) found.push(`${where}: ${p}`)
    } else if (typeof v === 'number') {
      for (const f of FORBIDDEN_DIGITS) if (String(v).includes(f)) found.push(`${where}: a forbidden number (${f.slice(0, 2)}…)`)
    } else if (Array.isArray(v)) {
      v.forEach((x, i) => walk(x, `${where}[${i}]`, key))
    } else if (v && typeof v === 'object') {
      for (const [k, x] of Object.entries(v)) {
        for (const p of problemsIn(k)) found.push(`${where} key: ${p}`)
        walk(x, `${where}.${k}`, k)
      }
    }
  }
  walk(data, '$')
  return found
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const file = process.argv[2] || path.join(path.dirname(fileURLToPath(import.meta.url)), '../../src/demo/data/fixtures.json')
  const found = checkFixtures(file)
  for (const p of found.slice(0, 200)) console.log(p)
  console.log(found.length ? `FAIL: ${found.length} problem(s) in ${file}` : `PASS: ${file} is clean`)
  process.exit(found.length ? 1 : 0)
}
