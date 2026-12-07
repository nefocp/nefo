// The public demo's build (npm run build:demo = vite build --mode demo):
// the same interface, started from src/demo/main.js (the fake API and the
// demo bar, then the panel's own main.js), written to web/dist-demo/.
// The normal build never sees src/demo/.
export function demoConfig(config) {
  return {
    ...config,
    plugins: [...config.plugins, demoEntry()],
    build: { ...config.build, outDir: 'dist-demo', emptyOutDir: true },
  }
}

function demoEntry() {
  return {
    name: 'nefo-demo-entry',
    transformIndexHtml: {
      order: 'pre',
      handler(html) {
        if (!html.includes('src="/src/main.js"')) throw new Error('index.html: the entry /src/main.js was not found')
        return html
          .replace('src="/src/main.js"', 'src="/src/demo/main.js"')
          .replace('<title>Nefo</title>', '<title>Nefo demo</title>')
      },
    },
  }
}
