<script setup>
// After "Sign out" in the demo: there is no sign-in form to show, only the
// way back in and a link to the project's website.
import { ref, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { loadUser } from '../auth.js'
import { BRAND, setDocumentTitle } from '../brand.js'
import { isDark, toggleTheme } from '../theme.js'
import LanguageSelect from '../components/LanguageSelect.vue'
import BrandMark from '../components/BrandMark.vue'
import Icon from '../components/Icon.vue'
import { signIn } from './server.js'
import { siteURL } from './site.js'

const { t, locale } = useI18n()
const router = useRouter()
const busy = ref(false)

onMounted(() => setDocumentTitle(t('demo.signed_out_title')))

async function back() {
  busy.value = true
  try {
    signIn()
    await loadUser()
    await router.replace({ name: 'dashboard' })
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="auth-page">
    <aside class="auth-hero">
      <div class="auth-brand"><BrandMark /><span class="brand-name">{{ BRAND.name }}</span></div>
      <div>
        <h2>{{ t('login.hero_title') }}</h2>
        <p>{{ t('login.hero_body') }}</p>
        <ul class="auth-points">
          <li><span class="auth-point-ico"><Icon name="globe" :size="17" /></span>{{ t('login.point_sites') }}</li>
          <li><span class="auth-point-ico"><Icon name="shieldCheck" :size="17" /></span>{{ t('login.point_secure') }}</li>
          <li><span class="auth-point-ico"><Icon name="archive" :size="17" /></span>{{ t('login.point_backups') }}</li>
        </ul>
      </div>
      <p class="auth-foot">{{ t('login.hero_foot') }}</p>
    </aside>
    <main class="auth-side">
      <div class="auth-tools">
        <button type="button" class="icon-btn" :aria-label="isDark ? t('nav.theme_light') : t('nav.theme_dark')" @click="toggleTheme">
          <Icon :name="isDark ? 'sun' : 'moon'" :size="18" />
        </button>
        <LanguageSelect />
      </div>
      <div class="auth-card">
        <div class="auth-brand auth-brand-small"><BrandMark :size="30" /><span class="brand-name">{{ BRAND.name }}</span></div>
        <div>
          <h1>{{ t('demo.signed_out_title') }}</h1>
          <p class="muted" style="margin: 0">{{ t('demo.signed_out_text') }}</p>
        </div>
        <button type="button" class="btn btn-primary btn-lg btn-block" :disabled="busy" @click="back">
          <span v-if="busy" class="spinner" aria-hidden="true"></span>
          {{ t('demo.back') }}
        </button>
        <a class="btn btn-lg btn-block" :href="siteURL(locale, '')" rel="noopener">{{ t('demo.website') }}</a>
      </div>
    </main>
  </div>
</template>

<style scoped>
@media (min-width: 901px) {
  .auth-brand-small { display: none; }
}
</style>
