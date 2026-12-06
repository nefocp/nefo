<script setup>
import { ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from './Icon.vue'
import { formatBytesL, formatNumber, relativeTime, formatDateTime } from '../format.js'
import { list } from '../data.js'

// The System page's disk usage tab: each local disk now, and the last scan
// of where its space goes (biggest folders, drill-down, biggest files). A
// scan is a job (scan / stop events); the page follows it in its job log.
const props = defineProps({
  data: { type: Object, required: true }, // GET api/system/disk-usage
  job: { type: Object, default: null },
  running: { type: Boolean, default: false },
})
const emit = defineEmits(['scan', 'stop', 'tab'])
const { t, locale } = useI18n()

const size = (n) => formatBytesL(n, locale.value)
const num = (n) => formatNumber(n, locale.value)
const scan = computed(() => props.data.scan)
const scanning = computed(() => props.running && props.job?.kind === 'disk_usage')

const pct = (used, total) => (total > 0 ? Math.round((used / total) * 100) : 0)
const level = (p) => (p >= 90 ? 'crit' : p >= 80 ? 'warn' : 'ok')

// The file systems now, with what the last scan found on each.
const disks = computed(() =>
  list(props.data.filesystems).map((f) => ({ ...f, scanned: list(scan.value?.filesystems).find((s) => s.mount === f.mount) || null })),
)

// ---- drill-down ----
const mount = ref('')
const trail = ref([]) // folder names below the mount
const scanned = computed(() => list(scan.value?.filesystems))
const fs = computed(() => scanned.value.find((s) => s.mount === mount.value) || scanned.value[0] || null)

watch(
  scanned,
  (all) => {
    if (!all.some((s) => s.mount === mount.value)) {
      mount.value = all[0]?.mount || ''
      trail.value = []
    }
  },
  { immediate: true },
)

function pickFS(m) {
  mount.value = m
  trail.value = []
}

const node = computed(() => {
  let n = fs.value?.root
  for (const name of trail.value) {
    const next = list(n?.children).find((k) => k.name === name)
    if (!next) break
    n = next
  }
  return n || null
})

const abs = (rel) => {
  const base = fs.value?.mount || '/'
  if (!rel) return base
  return base === '/' ? `/${rel}` : `${base}/${rel}`
}
const here = computed(() => abs(trail.value.join('/')))
const childPath = (name) => abs([...trail.value, name].join('/'))
const filesLink = (p) => ({ name: 'files', query: { path: p } })
const dirOf = (p) => p.slice(0, p.lastIndexOf('/')) || '/'

// Colours of the largest folders: the stacked bar and the rows share them.
const COLOURS = 6
const kids = computed(() => list(node.value?.children))
const share = (bytes) => (node.value?.bytes > 0 ? (bytes / node.value.bytes) * 100 : 0)
const shareText = (bytes) => {
  const s = share(bytes)
  return s > 0 && s < 1 ? '<1%' : `${Math.round(s)}%`
}

// Hints: what frees space in the well-known places.
function hintOf(p, opaque) {
  if (opaque || p === fs.value?.docker) return { text: 'system.du_hint_docker', tab: 'cleanup', label: 'system.tab_cleanup' }
  if (p === '/var/log' || p === '/var/log/journal') return { text: 'system.du_hint_logs', tab: 'cleanup', label: 'system.tab_cleanup' }
  if (p === '/var/cache/apt') return { text: 'system.du_hint_apt', tab: 'cleanup', label: 'system.tab_cleanup' }
  if (p === '/var/lib/panel-trash') return { text: 'system.du_hint_trash' }
  return null
}
const fileHint = (p) => (p === '/swapfile' || p === '/swap.img' ? { text: 'system.du_hint_swap', tab: 'swap', label: 'system.tab_swap' } : null)

const topFiles = computed(() => list(fs.value?.top_files).map((f) => ({ ...f, path: abs(f.path) })))
// The ten largest first; the rest on request.
const FILES_SHOWN = 10
const allFiles = ref(false)
const shownFiles = computed(() => (allFiles.value ? topFiles.value : topFiles.value.slice(0, FILES_SHOWN)))
</script>

<template>
  <div class="stack du">
    <!-- the disks now -->
    <section class="panel">
      <div class="panel-head">
        <h2 class="panel-title"><Icon name="disk" :size="17" />{{ t('system.du_title') }}</h2>
        <div class="row du-actions">
          <span v-if="scan" class="muted small">{{ t('system.du_scanned', { when: relativeTime(scan.scanned_at, locale), secs: num(Math.round(scan.seconds)) }) }}</span>
          <button v-if="scanning" type="button" class="btn btn-sm" @click="emit('stop')"><Icon name="stop" :size="15" />{{ t('system.du_stop') }}</button>
          <button v-else type="button" class="btn btn-primary btn-sm" :disabled="running" @click="emit('scan')">
            <Icon name="search" :size="15" />{{ scan ? t('system.du_rescan') : t('system.du_scan') }}
          </button>
        </div>
      </div>
      <p class="muted small du-intro">{{ t('system.du_intro') }}</p>
      <div v-if="disks.length" class="du-disks">
        <button
          v-for="d in disks"
          :key="d.mount"
          type="button"
          class="du-disk"
          :aria-pressed="!!d.scanned && fs?.mount === d.mount"
          :disabled="!d.scanned"
          @click="pickFS(d.mount)"
        >
          <span class="du-disk-top">
            <span class="du-disk-icon"><Icon name="disk" :size="17" /></span>
            <span class="du-disk-name">
              <span class="mono du-mount">{{ d.mount }}</span>
              <span class="muted small mono">{{ d.device }} · {{ d.type }}</span>
            </span>
            <span class="du-disk-pct" :class="level(pct(d.used, d.total))">{{ pct(d.used, d.total) }}%</span>
          </span>
          <span class="meter du-meter" role="meter" :aria-label="d.mount" aria-valuemin="0" aria-valuemax="100" :aria-valuenow="pct(d.used, d.total)">
            <span class="meter-fill" :class="`meter-${level(pct(d.used, d.total))}`" :style="{ width: `${Math.min(100, pct(d.used, d.total))}%` }"></span>
          </span>
          <span class="small du-disk-sub">
            <span>{{ t('system.du_used_of', { used: size(d.used), total: size(d.total) }) }}</span>
            <span class="muted">{{ t('system.du_free', { free: size(d.free) }) }}</span>
          </span>
        </button>
      </div>
      <p v-else class="muted sys-empty">{{ t('system.du_no_disks') }}</p>
    </section>

    <section v-if="!scan" class="panel">
      <div class="empty">
        <div class="empty-icon"><Icon name="bars" :size="26" /></div>
        <p class="empty-lead">{{ t('system.du_never') }}</p>
        <p class="muted small du-never-sub">{{ t('system.du_never_sub') }}</p>
        <button type="button" class="btn btn-primary" :disabled="running" @click="emit('scan')"><Icon name="search" />{{ t('system.du_scan') }}</button>
      </div>
    </section>

    <template v-else-if="fs">
      <p v-if="scan.truncated" class="alert alert-warn">{{ t('system.du_truncated') }}</p>
      <p v-if="fs.error" class="alert alert-crit pre-wrap">{{ t('system.du_error', { mount: fs.mount, error: fs.error }) }}</p>

      <!-- folders, from the mount point down -->
      <section v-if="node" class="panel">
        <div class="panel-head">
          <h2 class="panel-title"><Icon name="folder" :size="17" />{{ t('system.du_folders') }}</h2>
          <span class="muted small">{{ t('system.du_n_files', { n: num(node.files) }, node.files) }} · {{ t('system.du_n_dirs', { n: num(node.dirs) }, node.dirs) }}</span>
        </div>
        <div class="panel-tools du-crumbs-bar">
          <nav class="du-crumbs" :aria-label="t('files.location')">
            <button type="button" class="du-crumb mono" :aria-current="trail.length === 0 ? 'location' : undefined" @click="trail = []">{{ fs.mount }}</button>
            <template v-for="(c, i) in trail" :key="i">
              <Icon name="chevronRight" :size="14" class="muted" />
              <button type="button" class="du-crumb mono" :aria-current="i === trail.length - 1 ? 'location' : undefined" @click="trail = trail.slice(0, i + 1)">{{ c }}</button>
            </template>
          </nav>
          <span class="num du-total">{{ size(node.bytes) }}</span>
          <RouterLink :to="filesLink(here)" class="btn btn-sm"><Icon name="external" :size="14" />{{ t('system.du_open') }}</RouterLink>
        </div>

        <!-- the share of each folder, at a glance -->
        <div v-if="node.bytes > 0 && kids.length" class="du-stack" aria-hidden="true">
          <span v-for="(k, i) in kids.slice(0, COLOURS)" :key="k.name" :class="`du-c${i}`" :style="{ width: `${share(k.bytes)}%` }" :title="`${k.name} · ${size(k.bytes)}`"></span>
          <span class="du-cx" :style="{ flex: 1 }"></span>
        </div>

        <ul class="du-list">
          <li v-for="(k, i) in kids" :key="k.name" class="du-row">
            <span class="du-sw" :class="i < COLOURS ? `du-c${i}` : 'du-cx'" aria-hidden="true"></span>
            <span class="du-name">
              <button v-if="list(k.children).length" type="button" class="link-btn du-dir" @click="trail = [...trail, k.name]">
                <Icon name="folder" :size="15" /><span class="mono">{{ k.name }}</span><Icon name="chevronRight" :size="14" />
              </button>
              <span v-else class="du-dir"><Icon name="folder" :size="15" /><span class="mono">{{ k.name }}</span></span>
              <span v-if="hintOf(childPath(k.name), k.kind === 'opaque')" class="du-hint small muted">
                {{ t(hintOf(childPath(k.name), k.kind === 'opaque').text) }}
                <button v-if="hintOf(childPath(k.name), k.kind === 'opaque').tab" type="button" class="link-btn" @click="emit('tab', hintOf(childPath(k.name), k.kind === 'opaque').tab)">{{ t(hintOf(childPath(k.name), k.kind === 'opaque').label) }} →</button>
              </span>
            </span>
            <span class="du-bar"><span :class="i < COLOURS ? `du-c${i}` : 'du-cx'" :style="{ width: `${Math.max(share(k.bytes), 0.5)}%` }"></span></span>
            <span class="num du-size">{{ size(k.bytes) }}</span>
            <span class="num du-pct muted small">{{ shareText(k.bytes) }}</span>
            <RouterLink :to="filesLink(childPath(k.name))" class="icon-btn icon-btn-sm" :aria-label="t('system.du_open_name', { name: k.name })" :title="t('system.du_open')"><Icon name="external" :size="14" /></RouterLink>
          </li>
          <li v-if="node.other > 0" class="du-row du-other">
            <span class="du-sw du-cx" aria-hidden="true"></span>
            <span class="du-name"><span class="du-dir muted"><Icon name="file" :size="15" />{{ t('system.du_other') }}</span></span>
            <span class="du-bar"><span class="du-cx" :style="{ width: `${Math.max(share(node.other), 0.5)}%` }"></span></span>
            <span class="num du-size">{{ size(node.other) }}</span>
            <span class="num du-pct muted small">{{ shareText(node.other) }}</span>
            <span class="icon-btn-sm du-spacer" aria-hidden="true"></span>
          </li>
        </ul>
        <p v-if="node.unreadable" class="muted small du-note">{{ t('system.du_unreadable', { n: num(node.unreadable) }, node.unreadable) }}</p>
        <p v-if="trail.length === 0 && list(fs.skipped).length" class="muted small du-note">
          {{ t('system.du_skipped', { list: list(fs.skipped).map((s) => abs(s)).join(', ') }) }}
        </p>
      </section>

      <!-- the largest files -->
      <section class="panel">
        <div class="panel-head">
          <h2 class="panel-title"><Icon name="file" :size="17" />{{ t('system.du_files') }}</h2>
          <span class="muted small">{{ fs.mount }}</span>
        </div>
        <p v-if="!topFiles.length" class="muted sys-empty">{{ t('system.du_no_files') }}</p>
        <div v-else class="table-wrap">
          <table class="table du-files">
            <thead>
              <tr>
                <th>{{ t('files.col_name') }}</th>
                <th class="du-num-col">{{ t('files.col_size') }}</th>
                <th class="du-date-col">{{ t('files.col_modified') }}</th>
                <th class="actions"><span class="sr-only">{{ t('system.du_open') }}</span></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="f in shownFiles" :key="f.path">
                <td>
                  <span class="mono small du-path">{{ f.path }}</span>
                  <span v-if="fileHint(f.path)" class="du-hint small muted">
                    {{ t(fileHint(f.path).text) }}
                    <button type="button" class="link-btn" @click="emit('tab', fileHint(f.path).tab)">{{ t(fileHint(f.path).label) }} →</button>
                  </span>
                </td>
                <td class="num du-num-col nowrap"><strong>{{ size(f.bytes) }}</strong></td>
                <td class="small muted nowrap du-date-col" :title="formatDateTime(f.modified, locale)">{{ relativeTime(f.modified, locale) }}</td>
                <td class="actions">
                  <RouterLink :to="filesLink(dirOf(f.path))" class="icon-btn icon-btn-sm" :aria-label="t('system.du_open_name', { name: f.path })" :title="t('system.du_open')"><Icon name="external" :size="14" /></RouterLink>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-if="topFiles.length > shownFiles.length" class="panel-foot">
          <button type="button" class="btn btn-sm" @click="allFiles = true">{{ t('system.du_more_files', { n: topFiles.length - shownFiles.length }) }}</button>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.du-actions { gap: 10px; flex-wrap: wrap; justify-content: flex-end; }
.du-intro { margin: 0; padding: 0 18px 14px; max-width: 820px; line-height: 1.55; }
.sys-empty { margin: 0; padding: 18px; }
.du-never-sub { margin: 0 0 14px; max-width: 520px; text-align: center; line-height: 1.55; }
.du-disks { display: grid; grid-template-columns: repeat(auto-fill, minmax(260px, 1fr)); gap: 12px; padding: 0 18px 18px; }
.du-disk {
  display: flex; flex-direction: column; gap: 10px; text-align: left; padding: 14px; border-radius: 12px; cursor: pointer;
  border: 1px solid var(--border); background: var(--surface-2); color: var(--text); font: inherit;
}
.du-disk:disabled { cursor: default; }
.du-disk:not(:disabled):hover { border-color: var(--border-strong); }
.du-disk[aria-pressed='true'] { border-color: var(--accent); box-shadow: 0 0 0 3px var(--accent-ring); background: var(--surface); }
.du-disk-top { display: flex; align-items: center; gap: 10px; }
.du-disk-icon { width: 34px; height: 34px; border-radius: 9px; display: grid; place-items: center; background: var(--info-soft); color: var(--info); flex: none; }
.du-disk-name { display: flex; flex-direction: column; min-width: 0; flex: 1; }
.du-disk-name > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.du-mount { font-weight: 600; font-size: 14px; }
.du-disk-pct { font-size: 20px; font-weight: 700; font-variant-numeric: tabular-nums; }
.du-disk-pct.ok { color: var(--accent); }
.du-disk-pct.warn { color: var(--warn); }
.du-disk-pct.crit { color: var(--crit); }
.du-meter { display: block; height: 8px; }
.du-meter .meter-fill { display: block; }
.du-disk-sub { display: flex; justify-content: space-between; gap: 8px; flex-wrap: wrap; }

.du-crumbs-bar { gap: 10px; }
.du-crumbs { display: flex; flex-wrap: wrap; align-items: center; gap: 2px; flex: 1; min-width: 0; }
.du-crumb { min-height: 28px; padding: 0 7px; border: 0; border-radius: 7px; background: none; color: var(--text-2); font-size: 13px; cursor: pointer; }
.du-crumb:hover { background: var(--hover); color: var(--text); }
.du-crumb[aria-current] { color: var(--text); font-weight: 600; }
.du-total { font-weight: 700; font-size: 15px; }

.du-stack { display: flex; height: 14px; margin: 14px 18px 4px; border-radius: 7px; overflow: hidden; gap: 2px; background: var(--surface-3); }
.du-stack > span { min-width: 2px; }
.du-c0 { background: #2f6bdb; }
.du-c1 { background: #0d9488; }
.du-c2 { background: #7454e0; }
.du-c3 { background: #e0770f; }
.du-c4 { background: #db2777; }
.du-c5 { background: #65a30d; }
.du-cx { background: var(--border-strong); }

.du-list { list-style: none; margin: 0; padding: 6px 0 8px; }
.du-row {
  display: grid; grid-template-columns: 10px minmax(0, 1.4fr) minmax(80px, 1fr) 84px 46px 30px; align-items: center; gap: 12px;
  padding: 8px 18px; border-top: 1px solid var(--border);
}
.du-row:first-child { border-top: 0; }
.du-sw { width: 10px; height: 10px; border-radius: 3px; }
.du-name { min-width: 0; display: flex; flex-direction: column; gap: 2px; }
.du-dir { display: inline-flex; align-items: center; gap: 7px; min-width: 0; color: var(--text); font-weight: 600; font-size: 13.5px; text-align: left; }
.du-dir .mono { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.du-dir.muted { color: var(--muted); font-weight: 500; }
.du-hint { line-height: 1.45; }
.du-bar { display: block; height: 8px; border-radius: 999px; background: var(--surface-3); overflow: hidden; }
.du-bar > span { display: block; height: 100%; border-radius: 999px; }
.du-size { text-align: right; font-weight: 600; }
.du-pct { text-align: right; }
.du-spacer { width: 30px; }
.du-note { margin: 0; padding: 0 18px 14px; }
.du-path { overflow-wrap: anywhere; display: block; }
.du-files td .du-hint { display: block; margin-top: 2px; }
.du-num-col { text-align: right; }
.num { font-variant-numeric: tabular-nums; }

@media (max-width: 640px) {
  .du-row { grid-template-columns: 10px minmax(0, 1fr) auto 30px; row-gap: 6px; }
  .du-bar { grid-column: 2 / 4; grid-row: 2; }
  .du-pct { grid-column: 4; grid-row: 2; }
  .du-date-col { display: none; }
}
</style>
