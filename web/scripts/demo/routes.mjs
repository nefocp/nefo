// routes.mjs: what each POST, PUT and DELETE route of internal/api answers,
// read from the Go source, for the demo's fake backend (web/src/demo).
// Each entry is [method, pattern, kind]:
//   job      202 with the job itself (the interface follows it)
//   jobwrap  202 with {"job": ...} (and sometimes more)
//   created  201 with the new object
//   empty    204
//   ok       200 with an object
// and, for jobs, the job's kind as the Go code names it: "backup", or
// "compose_*" where the Go code adds a path value (the demo fills it in).
import fs from 'node:fs'
import path from 'node:path'

export function routeTable(apiDir) {
  const src = fs
    .readdirSync(apiDir)
    .filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'))
    .map((f) => fs.readFileSync(path.join(apiDir, f), 'utf8'))
    .join('\n')
  const funcs = {}
  for (const m of src.matchAll(/\nfunc \(s \*Server\) (\w+)\(/g)) {
    const end = src.indexOf('\nfunc ', m.index + 5)
    funcs[m[1]] = src.slice(m.index, end < 0 ? undefined : end)
  }
  // kind of one function, following the helpers it hands the request to
  function kind(name, depth = 0) {
    const b = funcs[name] || ''
    if (/StatusAccepted, job\.Snapshot\(\)/.test(b)) return 'job'
    if (/"job": job\.Snapshot\(\)|startDockerJob\(|StatusAccepted, setupStarted/.test(b)) return 'jobwrap'
    if (/StatusCreated/.test(b)) return 'created'
    if (/StatusNoContent/.test(b) && !/StatusOK/.test(b)) return 'empty'
    if (/writeJSON\(w, http\.Status(OK|Accepted)/.test(b)) return 'ok'
    if (depth < 3) {
      for (const m of b.matchAll(/s\.(\w+)\(w, r\b/g)) {
        if (/Error$|^opError$|^need|Supported$/.test(m[1])) continue
        const k = kind(m[1], depth + 1)
        if (k !== 'ok') return k
      }
    }
    return 'ok'
  }
  // the kind of the job a function starts, following the same helpers
  function jobKind(name, depth = 0) {
    const b = funcs[name] || ''
    const m = /(?:jobs\.Start|jobs\.StartAside|startSystemJob|startDockerJob)\((?:w, r, )?(?:"([a-z0-9_]+)"(\s*\+)?|diskUsageKind)/.exec(b)
    if (m) return m[1] ? m[1] + (m[2] ? '*' : '') : 'disk_usage'
    if (depth < 3) {
      for (const c of b.matchAll(/s\.(\w+)\(w, r\b/g)) {
        const k = jobKind(c[1], depth + 1)
        if (k) return k
      }
    }
    return ''
  }
  const out = []
  for (const m of src.matchAll(/mux\.Handle\("((?:POST|PUT|DELETE|PATCH) \/api\/[^"]+)", s\.\w+\(s\.(\w+)\)\)/g)) {
    const [method, pattern] = m[1].split(' ')
    const k = kind(m[2])
    const row = [method, pattern.replace(/^\/api\//, 'api/'), k]
    if (k === 'job' || k === 'jobwrap') row.push(jobKind(m[2]))
    out.push(row)
  }
  return out.sort((a, b) => (a[1] + a[0]).localeCompare(b[1] + b[0]))
}
