import { type Plugin, type ProxyOptions } from 'vite'
import { defineConfig } from 'vitest/config'
import react, { reactCompilerPreset } from '@vitejs/plugin-react'
import babel from '@rolldown/plugin-babel'
import tailwindcss from '@tailwindcss/vite'

import type { InputOptions } from 'rolldown'

// The dev server adds what patrol puts into index.html: the theme link and, over a preview (PATROL_URL), the fixture meta.
export const devHead = (env: Env, html: string): string => {
  const fixture = env.PATROL_URL ? '<meta name="patrol-fixture" content="live">' : ''
  return html.replace('</head>', `${fixture}<link rel="stylesheet" href="/patrol/theme.css"></head>`)
}

const patrolTheme = {
  name: 'patrol-theme',
  apply: 'serve' as const,
  transformIndexHtml: (html: string) => devHead(process.env, html),
}

// The build empties dist/; its tracked .gitignore keeps go:embed compiling in a checkout that has not built the page.
const keepIgnore: Plugin = {
  name: 'keep-dist-ignore',
  apply: 'build',
  generateBundle() {
    this.emitFile({ type: 'asset', fileName: '.gitignore', source: '*\n!.gitignore\n' })
  },
}

// `npm run dev` proxies the API to PATROL_URL, a `patrol preview`: a running patrol refuses the dev page's data. The
// Host guard wants the target's own address.
declare const process: { env: Record<string, string | undefined> }

type Env = Record<string, string | undefined>

// The Origin the target gets: its own for a request of the page at PATROL_DEV_ORIGIN, the address vite listens on; any
// other stays, as the request's Host proves nothing. Without PATROL_URL the target is the real patrol: none is rewritten.
export const devOrigin = (env: Env, origin: string | undefined): string | undefined =>
  env.PATROL_URL && env.PATROL_DEV_ORIGIN && origin === env.PATROL_DEV_ORIGIN ? new URL(env.PATROL_URL).origin : origin

// vite types the proxy as node's EventEmitter, which the page's config has no types of; `onError` ties the two shapes.
type Emitter = {
  onError: (err: Error) => void
  on?: (event: 'proxyReq', hook: (out: ProxyRequest, req: { headers: { origin?: string } }) => void) => void
}
type ProxyRequest = { setHeader: (name: string, value: string) => void }

export const devProxy = (env: Env): Record<string, ProxyOptions> => {
  const entry: ProxyOptions = {
    target: env.PATROL_URL ?? 'http://127.0.0.1:7307',
    changeOrigin: true,
    configure: (proxy: Emitter) => {
      proxy.on?.('proxyReq', (out, req) => {
        const origin = devOrigin(env, req.headers.origin)
        if (origin !== req.headers.origin && origin) out.setHeader('Origin', origin)
      })
    },
  }
  return { '/patrol/api': entry, '/patrol/theme.css': entry, '^/patrol/[a-z-]+$': entry }
}

const filePath = (rel: string) => decodeURIComponent(new URL(rel, import.meta.url).pathname)

// chunks.json is what `patrol bundle entry` reads: each chunk's static imports and repo-relative modules.
export const chunkMap: Plugin = {
  name: 'chunk-map',
  apply: 'build',
  generateBundle(_options, bundle) {
    const root = filePath('../')
    const chunks = Object.values(bundle)
      .filter(out => out.type === 'chunk')
      .map(c => ({
        file: c.fileName,
        isEntry: c.isEntry,
        imports: c.imports,
        modules: c.moduleIds.map(id => {
          const path = id.replace(/^\0/, '')
          return path.startsWith(root) ? path.slice(root.length) : path
        }),
      }))
    this.emitFile({ type: 'asset', fileName: 'chunks.json', source: JSON.stringify(chunks) })
  },
}

// virtual:local-pages imports the ui/index.tsx of each feature localgen listed in local-pages.json, but those in
// PATROL_LOCAL_PAGES_SKIP, the names a failed bundle named.
const LOCAL_PAGES = 'virtual:local-pages'
const localPages: Plugin = {
  name: 'local-pages',
  resolveId: id => (id === LOCAL_PAGES ? '\0' + LOCAL_PAGES : undefined),
  async load(id) {
    if (id !== '\0' + LOCAL_PAGES) return undefined
    let listed: unknown
    try {
      listed = JSON.parse(await this.fs.readFile(filePath('local-pages.json'), { encoding: 'utf8' }))
    } catch {
      listed = []
    }
    const skip = (process.env.PATROL_LOCAL_PAGES_SKIP ?? '').split(',')
    const names = (Array.isArray(listed) ? listed : []).filter(
      (n): n is string => typeof n === 'string' && /^[a-z][a-z0-9_-]*$/.test(n) && !skip.includes(n),
    )
    const imports = names.map(
      (n, i) => `import * as p${i} from ${JSON.stringify(filePath(`../local/features/${n}/ui/index.tsx`))}`,
    )
    const entries = names.map((n, i) => `${JSON.stringify(n)}: p${i}`)
    return [...imports, `export const localPages = { ${entries.join(', ')} }`].join('\n')
  },
}

// Strict (PATROL_BUNDLE_STRICT=1, `make ui-bundle`) raises an ineffective lazy import to a build error; otherwise it stays a warning.
export const strictBundleLog =
  (strict: boolean): NonNullable<InputOptions['onLog']> =>
  (level, log, defaultHandler) => {
    defaultHandler(strict && log.code === 'INEFFECTIVE_DYNAMIC_IMPORT' ? 'error' : level, log)
  }

// At most 2 workers a session within patrol's PATROL_CPUS share, and one per 2 GiB of PATROL_MEMORY_GIB, at least one.
export const vitestWorkers = (env: Record<string, string | undefined>): number | undefined => {
  const share = env.PATROL_CPUS ? Number(env.PATROL_CPUS) : undefined
  const workers = env.PATROL_SESSION ? Math.min(2, share ?? 2) : share
  if (!/^[1-9]\d*$/.test(env.PATROL_MEMORY_GIB ?? '')) return workers
  const cap = Math.max(1, Math.floor(Number(env.PATROL_MEMORY_GIB) / 2))
  return Math.min(workers ?? cap, cap)
}

const pkgs = (names: string) => new RegExp(`node_modules[\\\\/](?:${names})[\\\\/]`)

// Library chunks keep their file names across builds that change only ui/src. A regex that misses a package leaves it
// in a shared chunk; Rolldown's runtime has its own chunk, `rolldown-runtime-*.js`, so no library chunk imports the entry.
const libraryGroups = [
  { name: 'react', test: pkgs('react|react-dom|scheduler'), priority: 30 },
  { name: 'motion', test: pkgs('motion|framer-motion|motion-dom|motion-utils'), priority: 20 },
  {
    name: 'markdown',
    test: pkgs(
      [
        'react-markdown|remark-[^\\\\/]+|rehype-[^\\\\/]+|micromark[^\\\\/]*|mdast-util-[^\\\\/]+|hast-util-[^\\\\/]+',
        'unist-util-[^\\\\/]+|unified|vfile[^\\\\/]*|property-information|bail|ccount|character-entities[^\\\\/]*',
        'character-reference-invalid|comma-separated-tokens|decode-named-character-reference|devlop|extend',
        'estree-util-is-identifier-name|html-url-attributes|inline-style-parser|is-alphabetical|is-alphanumerical',
        'is-decimal|is-hexadecimal|is-plain-obj|longest-streak|markdown-table|space-separated-tokens',
        'stringify-entities|style-to-js|style-to-object|trim-lines|trough|zwitch',
      ].join('|'),
    ),
    priority: 10,
  },
]

export const babelOptions: Parameters<typeof babel>[0] & { browserslistConfigFile: false } = {
  presets: [reactCompilerPreset()],
  parallel: true,
  browserslistConfigFile: false, // without it, or with only `targets`, the host build searches above ui/ for browserslist files
}

export default defineConfig(({ command }) => ({
  base: '/patrol/',
  css: { postcss: {} }, // without it the host build runs a PostCSS config found above ui/
  plugins: [
    react(),
    babel({ ...babelOptions, sourceMap: command !== 'build' }), // build.sourcemap is off
    tailwindcss(),
    patrolTheme,
    keepIgnore,
    localPages,
    chunkMap,
  ],
  test: {
    environment: 'jsdom',
    pool: 'vmThreads', // half the CPU of a fresh jsdom per file in a forked worker; each file keeps its own context
    vmMemoryLimit: '1.5GiB', // the default lets each VM worker grow to 1/maxWorkers of RAM
    // an explicit `reporters: undefined` leaves vitest with no reporter, and a run prints nothing
    ...(process.env.PATROL_VITEST_JSON ? { reporters: ['default', './src/times-reporter.ts'] } : {}),
    setupFiles: ['src/test-setup.ts'],
    include: ['src/**/*.test.{ts,tsx}'],
    maxWorkers: vitestWorkers(process.env),
    testTimeout: 120000, // parallel runs stretch jsdom tests and hooks past vitest's defaults
    hookTimeout: 120000,
    css: { include: [/src\/index\.css/] }, // the UI kit reads its colours and keyframes from the stylesheet
    // check.mjs keys each test file's green result on the modules vitest records it loading
    ...(process.env.PATROL_VITEST_DEPS === '1' ? { experimental: { recordDependencies: true } } : {}),
  },
  build: {
    outDir: '../app/internal/web/dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 510, // ENTRY_KB in budget.mjs
    rolldownOptions: {
      checks: { bundlerTimings: false }, // the React Compiler plugin is slow by design
      onLog: strictBundleLog(process.env.PATROL_BUNDLE_STRICT === '1'),
      // keepNames: a page error's `commits:` line names the components that rendered.
      output: { codeSplitting: { groups: libraryGroups }, keepNames: true },
    },
  },
  resolve: {
    dedupe: ['react', 'react-dom'], // a page under ../local/features resolves its bare imports from ui/node_modules
  },
  server: {
    fs: { allow: ['.', '../.claude', '../cmux', '../docs', '../app/internal/features', '../local/features'] }, // the duty page imports the steward skill and designer agent from ../.claude; the designer's member page imports ../docs/ui; tests read ../cmux and the features manifest; ../local/features holds the local pages
    proxy: devProxy(process.env),
  },
}))
