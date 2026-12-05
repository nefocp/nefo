import { reactive } from 'vue'
import { api } from './api.js'

// phpMyAdmin and Adminer open on the panel's second port, the tools port:
// another origin, so a script in one of their pages cannot act as the
// panel. The panel asks for a ticket that works once (POST
// api/dbtools/ticket), checks that the browser reaches the port, and opens
// the tool in a new tab with the ticket in the address; the tools port
// trades it for a cookie of its own.

// blocked is what DbToolBlocked.vue shows when the browser cannot reach the
// tools port: { reason: 'timeout' | 'refused' | 'popup', port, panel, url }.
export const blocked = reactive({ reason: '', port: 0, panel: 0, url: '', tool: '' })

export function clearBlocked() {
  blocked.reason = ''
}

function panelPort() {
  return Number(window.location.port) || (window.location.protocol === 'https:' ? 443 : 80)
}

// probe asks the tools port for /dbtools/ping without reading the answer
// (no-cors). It answers "ok", "timeout" (no answer: a firewall drops the
// packets) or "refused" (the connection failed at once: the port is closed,
// or the browser does not accept its certificate yet).
async function probe(origin, ms = 6000) {
  const ctl = new AbortController()
  const timer = setTimeout(() => ctl.abort(), ms)
  try {
    await fetch(`${origin}/dbtools/ping`, { mode: 'no-cors', cache: 'no-store', credentials: 'omit', signal: ctl.signal })
    return 'ok'
  } catch {
    return ctl.signal.aborted ? 'timeout' : 'refused'
  } finally {
    clearTimeout(timer)
  }
}

// openDBTool opens tool ("phpmyadmin" or "adminer") in a new tab, at path
// below the tool's address (such as "index.php?route=/sql&db=shop"). It
// throws the API's errors (such as dbtools_port_closed); when the browser
// cannot reach the port, it fills blocked instead.
export async function openDBTool(tool, path = '') {
  clearBlocked()
  // The tab opens now, during the click, or the browser blocks it; it gets
  // its address once the ticket is there.
  const w = window.open('', '_blank')
  if (w) {
    try {
      w.opener = null
    } catch {
      // nothing to cut
    }
  }
  try {
    const tk = await api('POST', 'api/dbtools/ticket', { tool })
    const origin = `${window.location.protocol}//${window.location.hostname}:${tk.port}`
    const base = `${origin}${tk.path}${path}`
    const url = `${base}${base.includes('?') ? '&' : '?'}${tk.param}=${encodeURIComponent(tk.ticket)}`
    const state = await probe(origin)
    if (state !== 'ok') {
      w?.close()
      Object.assign(blocked, { reason: state, port: tk.port, panel: panelPort(), url: `${origin}${tk.path}`, tool })
      return
    }
    if (w && !w.closed) {
      w.location.replace(url)
      return
    }
    // No tab (pop-ups blocked): a link the administrator clicks, within
    // the ticket's 30 seconds.
    Object.assign(blocked, { reason: 'popup', port: tk.port, panel: panelPort(), url, tool })
  } catch (e) {
    w?.close()
    throw e
  }
}
