// Puts the demo's fake API (server.js) between the panel's interface and the
// network: fetch, XMLHttpRequest (uploads), WebSocket (terminals),
// window.open (WordPress sign-in, database tools), links to downloads and the
// pictures the interface loads from the API. The demo requests nothing but
// its own static files.
import { handle } from './server.js'
import { toast } from '../toast.js'
import { i18n } from '../i18n.js'
import { LOGOS } from '../logos.js'
import previewFiles from './data/previews.json'

const logos = import.meta.glob('./data/logos/*', { eager: true, query: '?url', import: 'default' })
const pictures = import.meta.glob('./data/previews/*', { eager: true, query: '?url', import: 'default' })
const pictureOf = Object.fromEntries(Object.entries(previewFiles).map(([p, f]) => [p, pictures[`./data/previews/${f}`]]))

const unavailableText = () => i18n.global.t('errors.demo_unavailable')
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

// apiPath is "api/..." with its query for an address of the panel's API on
// this site, or null.
function apiPath(url) {
  let u
  try {
    u = new URL(String(url), window.location.href)
  } catch {
    return null
  }
  if (u.origin !== window.location.origin) return null
  const i = u.pathname.indexOf('/api/')
  return i < 0 ? null : u.pathname.slice(i + 1) + u.search
}

async function answer(method, path, body) {
  let data
  if (typeof body === 'string' && body) {
    try {
      data = JSON.parse(body)
    } catch {
      data = undefined
    }
  }
  const r = await handle(method, path, data)
  // a short wait, as over a network: the interface shows its busy states
  await sleep(method === 'GET' ? 40 + Math.random() * 60 : 180 + Math.random() * 160)
  if (r.status === 204 || r.body === null) return new Response(null, { status: r.status })
  return new Response(JSON.stringify(r.body), { status: r.status, headers: { 'Content-Type': 'application/json' } })
}

// ---- fetch ----
const realFetch = window.fetch.bind(window)
window.fetch = function demoFetch(input, init = {}) {
  const req = typeof input === 'object' && input && 'url' in input ? input : null
  const url = req ? req.url : String(input)
  const method = String(init.method || req?.method || 'GET').toUpperCase()
  const p = apiPath(url)
  if (p) return answer(method, p, init.body)
  let u
  try {
    u = new URL(url, window.location.href)
  } catch {
    return Promise.reject(new TypeError('bad address'))
  }
  if (u.origin === window.location.origin) return realFetch(input, init)
  // the database tools' port, outside services: never in the demo
  return Promise.reject(new TypeError('The demo makes no requests to other sites'))
}

// ---- XMLHttpRequest: the uploads ----
const RealXHR = window.XMLHttpRequest
class DemoXHR {
  constructor() {
    this.readyState = 0
    this.status = 0
    this.responseText = ''
    this.upload = { onprogress: null, addEventListener() {} }
    this._listeners = {}
  }
  open(method, url) {
    this._method = String(method).toUpperCase()
    this._url = url
    this._api = apiPath(url)
    if (!this._api) {
      this._real = new RealXHR()
      this._real.open(method, url)
    }
    this.readyState = 1
  }
  setRequestHeader(k, v) {
    this._real?.setRequestHeader(k, v)
  }
  addEventListener(type, fn) {
    ;(this._listeners[type] ||= []).push(fn)
  }
  _emit(type) {
    this[`on${type}`]?.({ type, target: this })
    for (const fn of this._listeners[type] || []) fn({ type, target: this })
  }
  send(body) {
    if (this._real) {
      const r = this._real
      r.onload = () => {
        Object.assign(this, { status: r.status, responseText: r.responseText, readyState: 4 })
        this._emit('load')
      }
      r.onerror = () => this._emit('error')
      return r.send(body)
    }
    // uploads (files, WordPress plugins) need a real server
    const p = handle(this._method, this._api, typeof body === 'string' ? safeJSON(body) : undefined)
    p.then(async (r) => {
      await sleep(200)
      this.status = r.status
      this.responseText = r.body === null ? '' : JSON.stringify(r.body)
      this.readyState = 4
      this._emit('load')
      this._emit('loadend')
    })
  }
  abort() {
    this._real?.abort()
  }
  getResponseHeader() {
    return 'application/json'
  }
}
function safeJSON(s) {
  try {
    return JSON.parse(s)
  } catch {
    return undefined
  }
}
window.XMLHttpRequest = DemoXHR

// ---- WebSocket: the terminals say "not available" ----
class DemoSocket {
  static CONNECTING = 0
  static OPEN = 1
  static CLOSING = 2
  static CLOSED = 3
  constructor(url) {
    this.url = String(url)
    this.readyState = 0
    this.binaryType = 'blob'
    this._listeners = {}
    setTimeout(() => {
      this.readyState = 3
      const e = { code: 4003, reason: 'demo_unavailable', wasClean: true, type: 'close' }
      this.onclose?.(e)
      for (const fn of this._listeners.close || []) fn(e)
    }, 400)
  }
  addEventListener(type, fn) {
    ;(this._listeners[type] ||= []).push(fn)
  }
  removeEventListener() {}
  send() {}
  close() {
    this.readyState = 3
  }
}
window.WebSocket = DemoSocket

// ---- window.open: the panel's own pages (WordPress sign-in, database tools) ----
const realOpen = window.open.bind(window)
window.open = function demoOpen(url, target, features) {
  if (!url || apiPath(url)) {
    // A stand-in tab that the page can close; the API call that follows
    // answers "not available in the demo".
    return { closed: false, opener: null, close() { this.closed = true }, focus() {}, location: { replace() {}, assign() {}, href: '' } }
  }
  return realOpen(url, target, features)
}

// ---- links to downloads and exports ----
document.addEventListener(
  'click',
  (e) => {
    const a = e.target instanceof Element ? e.target.closest('a[href]') : null
    if (a && apiPath(a.getAttribute('href'))) {
      e.preventDefault()
      e.stopPropagation()
      toast(unavailableText(), 'crit', 4500)
    }
  },
  true,
)

// ---- pictures from the API: App store logos and file previews ----
const PLACEHOLDER = 'data:image/svg+xml,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="320" height="200" viewBox="0 0 320 200"><rect width="320" height="200" rx="16" fill="#e2e8f0"/><path d="M110 140l40-48 28 32 18-20 34 36z" fill="#94a3b8"/><circle cx="200" cy="72" r="14" fill="#94a3b8"/></svg>')
function picture(src) {
  const p = apiPath(src)
  if (!p) return src
  const [path, qs = ''] = p.split('?')
  const logo = /^api\/apps\/logos\/([^/]+)$/.exec(path)
  if (logo) {
    const key = decodeURIComponent(logo[1])
    if (LOGOS[key]) return LOGOS[key]
    const hit = Object.entries(logos).find(([f]) => f.replace(/^.*\//, '').replace(/\.\w+$/, '') === key)
    return hit ? hit[1] : PLACEHOLDER
  }
  if (path === 'api/files/preview') return pictureOf[new URLSearchParams(qs).get('path')] || PLACEHOLDER
  return PLACEHOLDER
}
for (const proto of [HTMLImageElement.prototype, HTMLSourceElement.prototype]) {
  const desc = Object.getOwnPropertyDescriptor(proto, 'src')
  if (desc?.set) Object.defineProperty(proto, 'src', { ...desc, set(v) { desc.set.call(this, picture(v)) } })
}
const setAttribute = Element.prototype.setAttribute
Element.prototype.setAttribute = function (name, value) {
  if (name === 'src' && (this instanceof HTMLImageElement || this instanceof HTMLSourceElement)) value = picture(value)
  return setAttribute.call(this, name, value)
}
