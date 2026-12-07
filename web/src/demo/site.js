// Links to the project's website, in the visitor's language where the
// website has that language (English pages have no prefix).
const SITE_LANGS = ['vi', 'zh', 'es', 'pt', 'ru', 'id']

export function siteURL(locale, path) {
  const lang = SITE_LANGS.includes(locale) ? locale + '/' : ''
  return 'https://nefo.io/' + lang + path
}
