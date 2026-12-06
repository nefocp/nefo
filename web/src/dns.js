// Shared by the DNS page, "point DNS here" in the site drawer and
// Settings → DNS providers.
import { i18n } from './i18n.js'

// The record types the panel can add and change (the others are listed
// read-only), and those Cloudflare can proxy.
export const EDITABLE = ['A', 'AAAA', 'CNAME', 'TXT', 'MX', 'CAA']
export const PROXIABLE = ['A', 'AAAA', 'CNAME']

// TTL choices in seconds; 1 is "automatic" (Cloudflare's own, or the
// provider's default TTL).
export const TTLS = [1, 60, 120, 300, 600, 900, 1800, 3600, 7200, 18000, 43200, 86400]

// The TTL choices a zone's provider accepts, and the record's own TTL.
export function ttlChoices(zone, current) {
  const min = zone?.min_ttl || 0
  const list = TTLS.filter((x) => x === 1 || x >= min)
  const n = Number(current)
  return n && !list.includes(n) ? [...list, n].sort((a, b) => a - b) : list
}

export function ttlText(ttl, t, zone) {
  if (!ttl || ttl === 1) {
    // "Auto" is a fixed TTL at providers without their own automatic one.
    const d = zone?.default_ttl
    return d && d !== 1 ? `${t('dns.ttl_auto')} (${ttlText(d, t)})` : t('dns.ttl_auto')
  }
  if (ttl % 86400 === 0) return t('dns.ttl_day', { n: ttl / 86400 }, ttl / 86400)
  if (ttl % 3600 === 0) return t('dns.ttl_h', { n: ttl / 3600 })
  if (ttl % 60 === 0) return t('dns.ttl_min', { n: ttl / 60 })
  return t('dns.ttl_s', { n: ttl })
}

// A colour and a short mark for each provider, for the account tiles.
const MARKS = {
  cloudflare: ['CF', '#f38020'],
  digitalocean: ['DO', '#0069ff'],
  hetzner: ['HZ', '#d50c2d'],
  vultr: ['VU', '#007bfc'],
  linode: ['AK', '#009cde'],
  route53: ['R53', '#8c4fff'],
  porkbun: ['PB', '#d9467a'],
  namecheap: ['NC', '#de3723'],
  gandi: ['GA', '#1aa39a'],
}
export const providerMark = (kind) => MARKS[kind]?.[0] || (kind || '?').slice(0, 2).toUpperCase()
export const providerColor = (kind) => MARKS[kind]?.[1] || '#64748b'

// The error of an account whose zones could not be listed ({ code,
// detail }, as the API sends it), as a sentence.
export function accountError(st) {
  const { t, te } = i18n.global
  const key = `errors.${st.code}`
  return te(key) ? t(key, { detail: st.detail || '' }) : st.detail || t('errors.unknown')
}

// The name this panel is opened with, when it is a name and not an IP
// address: Cloudflare's proxy does not pass the panel's port, so it must
// stay "DNS only".
const host = (typeof location !== 'undefined' ? location.hostname : '').toLowerCase()
export const panelHost = !host || host === 'localhost' || /^[\d.]+$/.test(host) || host.includes(':') || host.startsWith('[') ? '' : host
