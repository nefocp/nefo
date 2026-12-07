// The demo's additions to the interface: its texts, the bar at the top of
// every page and the page after signing out. Nothing here changes the
// panel's own files; main.js (demo) loads this before the panel's main.js.
import { createApp, watch } from 'vue'
import { i18n } from '../i18n.js'
import { router } from '../router.js'
import { messages } from './messages.js'
import DemoBar from './DemoBar.vue'
import SignedOut from './SignedOut.vue'
import './demo.css'

// Texts: English now, every other language right after it was loaded (the
// panel's i18n.js loads a language once, then switches to it).
i18n.global.mergeLocaleMessage('en', messages.en)
watch(
  i18n.global.locale,
  (code) => {
    if (code !== 'en' && messages[code]) i18n.global.mergeLocaleMessage(code, messages[code])
  },
  { flush: 'sync' },
)

// Signing out leads to the demo's own page instead of the sign-in form.
router.addRoute({ path: '/signed-out', name: 'demo-signed-out', meta: { public: true }, component: SignedOut })
router.beforeEach((to) => (to.name === 'login' ? { name: 'demo-signed-out', replace: true } : true))

// The bar: a small app of its own above the panel's, shown once the panel
// is on screen (its language is set by then).
document.documentElement.classList.add('demo')
const holder = document.createElement('div')
document.body.prepend(holder)
const app = document.getElementById('app')
const mount = () => {
  createApp(DemoBar).mount(holder)
  const bar = holder.firstElementChild
  const setHeight = () => document.documentElement.style.setProperty('--demo-bar-h', `${bar.offsetHeight}px`)
  setHeight()
  new ResizeObserver(setHeight).observe(bar)
}
if (app?.firstElementChild) mount()
else {
  const mo = new MutationObserver(() => {
    if (!app.firstElementChild) return
    mo.disconnect()
    mount()
  })
  mo.observe(app, { childList: true })
}
