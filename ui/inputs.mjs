// The UI checks' green results keyed by content: a file reruns a check only when an input of its key changed.
// Keys hold repo-relative paths only, so lanes, batches and main share one store.
import { createHash, randomBytes } from 'node:crypto'
import { globSync, mkdirSync, readdirSync, readFileSync, renameSync, statSync, writeFileSync } from 'node:fs'
import { dirname, join, matchesGlob, relative, resolve, sep } from 'node:path'

import ts from 'typescript'

const DEP_SETS = 8
const DEPS_VERSION = 2
const LOCK = 'ui/package-lock.json'
const TEST_FILE = /^ui\/src\/.*\.test\.tsx?$/
const SCRIPT_FILE = /\.(?:[cm]?[jt]sx?)$/
// The files whose contents the linters and TypeScript read; of any other import only the path matters.
const LINT_READ = /\.(?:[cm]?[jt]sx?|json)$/
const READS_DISK = /node:fs|getBuiltinModule|child_process/
const STYLESHEET_IMPORT = /\bimport\s*(?:[^'"]*?\bfrom\s*)?['"][^'"]*index\.css['"]/

// Test files that read files outside their import graph, with those files.
const DISK_INPUTS = {
  'ui/src/stamp-script.test.ts': ['ui/stamp.mjs'],
  'ui/src/check-script.test.ts': ['ui/check.mjs', 'ui/check-rss.mjs', 'ui/inputs.mjs'],
  'ui/src/inputs-script.test.ts': ['ui/inputs.mjs'],
  'ui/src/lib/format-check.test.ts': ['ui/format-check.mjs'],
  'ui/src/lib/budget.test.ts': ['ui/budget.mjs'],
  'ui/src/scene/critter.test.ts': ['app/internal/agents/agents.yml'],
  'ui/src/sdk/cycle-rule.test.ts': ['ui/eslint-cycle.js'],
  'ui/src/lint-clamp.test.ts': ['ui/eslint-clamp.js'],
  'ui/src/lint-text-size.test.ts': ['ui/eslint-text-size.js'],
  'ui/src/lint-oxlint.test.ts': ['ui/lint.mjs', 'ui/linecap.mjs', 'ui/.oxlintrc.json'],
  'ui/src/lint-linecap.test.ts': ['ui/lint.mjs', 'ui/linecap.mjs', 'ui/.oxlintrc.json'],
}

// The scripts that run the tools and record their results: a change of theirs drops every green result.
const RUNNERS = ['ui/check.mjs', 'ui/inputs.mjs']
const TEST_GLOBALS = [...RUNNERS, 'ui/package.json', 'ui/tsconfig.json', 'ui/local-pages.json']
const TEST_GRAPHS = ['ui/vite.config.ts', 'ui/src/test-setup.ts', 'ui/src/times-reporter.ts']
const LINT_GLOBALS = [
  ...RUNNERS,
  'ui/lint.mjs',
  'ui/linecap.mjs',
  'ui/.oxlintrc.json',
  'ui/eslint.config.js',
  'ui/eslint-clamp.js',
  'ui/eslint-cycle.js',
  'ui/eslint-text-size.js',
  'ui/eslint-zones.js',
  'ui/src/api/needs.json',
]
const FORMAT_GLOBALS = [...RUNNERS, 'ui/format-check.mjs', 'ui/.prettierrc', 'ui/.prettierignore', 'ui/src/index.css']

const sha = data => createHash('sha256').update(data).digest('hex')
const slash = p => p.split(sep).join('/')
const repoPath = (repo, abs) => slash(relative(repo, abs))

export function storeDir(env, ui) {
  return env.PATROL_UI_CACHE || join(ui, 'node_modules', '.cache', 'ui-inputs')
}

// Every file under ui/ but node_modules, repo-relative path -> sha256.
export function snapshot(repo) {
  const snap = new Map()
  const walk = dir => {
    for (const e of readdirSync(join(repo, dir), { withFileTypes: true })) {
      const rel = `${dir}/${e.name}`
      if (e.isDirectory() && e.name !== 'node_modules') walk(rel)
      else if (e.isFile()) snap.set(rel, sha(readFileSync(join(repo, rel))))
    }
  }
  walk('ui')
  return snap
}

// The memo of one snapshot: files outside it are hashed once, on first read.
const memos = new WeakMap()

function context(repo, snap) {
  let m = memos.get(snap)
  if (!m || m.repo !== repo) {
    m = { repo, snap, lists: new Map(), imports: new Map(), globs: new Map(), texts: new Map(), lint: new Map() }
    memos.set(snap, m)
  }
  return m
}

// null: unreadable.
function hashOf(ctx, rel) {
  if (!ctx.snap.has(rel)) {
    try {
      ctx.snap.set(rel, sha(readFileSync(join(ctx.repo, rel))))
    } catch {
      ctx.snap.set(rel, null)
    }
  }
  return ctx.snap.get(rel)
}

const hashOrAbsent = (ctx, rel) => hashOf(ctx, rel) ?? 'absent'

function textOf(ctx, rel) {
  if (!ctx.texts.has(rel)) {
    try {
      ctx.texts.set(rel, readFileSync(join(ctx.repo, rel), 'utf8'))
    } catch {
      ctx.texts.set(rel, null)
    }
  }
  return ctx.texts.get(rel)
}

function listing(ctx, dir) {
  if (!ctx.lists.has(dir)) {
    let names
    try {
      names = readdirSync(join(ctx.repo, dir)).sort().join('\n')
    } catch {
      names = null
    }
    ctx.lists.set(dir, names)
  }
  return ctx.lists.get(dir)
}

function skipSpace(text, i) {
  while (i < text.length && /\s/.test(text[i])) i++
  return i
}

const GLOB_CALL = 'import.meta.glob'
const STRING = /^(['"])([^'"\n]*)\1/

// The pattern lists of each literal glob call in text; null when one has no literal patterns.
function globCalls(text) {
  const out = []
  for (let at = text.indexOf(GLOB_CALL); at !== -1; at = text.indexOf(GLOB_CALL, at + 1)) {
    let i = at + GLOB_CALL.length
    if (/[\w$]/.test(text[i] ?? '')) continue
    i = skipSpace(text, i)
    if (text[i] === '<') {
      let depth = 0
      for (; i < text.length; i++) {
        if (text[i] === '<') depth++
        else if (text[i] === '>' && --depth === 0) break
      }
      i = skipSpace(text, i + 1)
    }
    if (text[i] !== '(') continue
    i = skipSpace(text, i + 1)
    const one = STRING.exec(text.slice(i))
    if (one) {
      out.push([one[2]])
      continue
    }
    if (text[i] !== '[') return null
    const end = text.indexOf(']', i)
    if (end === -1) return null
    const inner = text.slice(i + 1, end)
    const patterns = [...inner.matchAll(/(['"])([^'"\n]*)\1/g)].map(m => m[2])
    if (inner.replace(/(['"])([^'"\n]*)\1/g, '').replace(/[\s,]/g, '') !== '') return null
    out.push(patterns)
  }
  return out
}

const noModules = p => /(?:^|[\\/])node_modules$/.test(p)

// The repo-relative files a glob call in rel matches, sorted; null for a pattern vite would not take as a path.
function expandGlob(ctx, rel, patterns) {
  const base = dirname(join(ctx.repo, rel))
  const absolute = p => (p.startsWith('/') ? join(ctx.repo, 'ui', p) : resolve(base, p))
  const include = patterns.filter(p => !p.startsWith('!'))
  const exclude = patterns.filter(p => p.startsWith('!')).map(p => absolute(p.slice(1)))
  if (!patterns.every(p => /^!?(?:\.\.?\/|\/)/.test(p))) return null
  const found = new Set()
  for (const p of include)
    for (const f of globSync(p.startsWith('/') ? `.${p}` : p, {
      cwd: p.startsWith('/') ? join(ctx.repo, 'ui') : base,
      exclude: noModules,
    })) {
      const abs = resolve(p.startsWith('/') ? join(ctx.repo, 'ui') : base, f)
      if (!exclude.some(x => matchesGlob(abs, x))) found.add(repoPath(ctx.repo, abs))
    }
  return [...found].filter(f => statSync(join(ctx.repo, f), { throwIfNoEntry: false })?.isFile()).sort()
}

// Each literal glob call's matches in rel; null when a call is not literal.
function globsOf(ctx, rel) {
  if (!ctx.globs.has(rel)) {
    const text = textOf(ctx, rel)
    let out = []
    if (text?.includes(GLOB_CALL)) {
      const calls = globCalls(text)
      out = calls && calls.map(c => expandGlob(ctx, rel, c))
      if (out?.includes(null)) out = null
    }
    ctx.globs.set(rel, out)
  }
  return ctx.globs.get(rel)
}

const tsOptions = new Map()

function compilerOptions(repo) {
  const ui = join(repo, 'ui')
  if (!tsOptions.has(ui)) {
    const read = ts.readConfigFile(join(ui, 'tsconfig.json'), ts.sys.readFile)
    tsOptions.set(ui, read.error ? {} : ts.parseJsonConfigFileContent(read.config, ts.sys, ui).options)
  }
  return tsOptions.get(ui)
}

const isFile = abs => statSync(abs, { throwIfNoEntry: false })?.isFile() ?? false

// The repo files rel imports, type-only imports, re-exports and glob matches included; null when a relative import
// does not resolve.
function importsOf(ctx, rel) {
  if (ctx.imports.has(rel)) return ctx.imports.get(rel)
  let out = []
  // A missing file imports nothing; its key part is `absent`.
  const text = SCRIPT_FILE.test(rel) ? textOf(ctx, rel) : ''
  if (text) {
    const abs = join(ctx.repo, rel)
    const info = ts.preProcessFile(text, true, true)
    const specs = [...info.importedFiles, ...info.referencedFiles].map(f => f.fileName)
    for (const spec of specs) {
      if (!/^(?:\.\.?(?:\/|$)|\/)/.test(spec)) continue
      const clean = spec.replace(/[?#].*$/, '')
      const found = ts.resolveModuleName(clean, abs, compilerOptions(ctx.repo), ts.sys).resolvedModule
      const target = found && !found.isExternalLibraryImport ? found.resolvedFileName : resolve(dirname(abs), clean)
      if (!isFile(target)) {
        out = null
        break
      }
      out.push(repoPath(ctx.repo, target))
    }
    const globs = out && globsOf(ctx, rel)
    out = globs && [...out, ...globs.flat()]
  }
  ctx.imports.set(rel, out)
  return out
}

// rel and every repo file it reaches through importsOf, sorted; null on any doubt.
function closure(ctx, rel) {
  const seen = new Set([rel])
  const todo = [rel]
  while (todo.length) {
    const next = importsOf(ctx, todo.pop())
    if (next === null) return null
    for (const f of next)
      if (!seen.has(f) && !f.split('/').includes('node_modules')) {
        seen.add(f)
        todo.push(f)
      }
  }
  return [...seen].sort()
}

function digest(parts) {
  const h = createHash('sha256')
  for (const p of parts) h.update(String(p)).update('\0')
  return h.digest('hex')
}

const contents = (ctx, files) => files.map(f => `${f}=${hashOrAbsent(ctx, f)}`)

function testGlobal(ctx, env) {
  const graphs = TEST_GRAPHS.map(f => closure(ctx, f))
  if (graphs.includes(null)) return null
  const files = [...new Set([LOCK, ...TEST_GLOBALS, ...TEST_GRAPHS, ...graphs.flat()])].sort()
  return digest(['test', process.version, `skip=${env.PATROL_LOCAL_PAGES_SKIP ?? ''}`, ...contents(ctx, files)])
}

// The files snapshot walked, without those hashed later.
const uiFiles = snap =>
  [...snap]
    .filter(([f, hash]) => hash !== null && f.startsWith('ui/') && !f.includes('/node_modules/'))
    .map(([f]) => f)
    .sort()

function lintGlobal(ctx) {
  const ambient = uiFiles(ctx.snap).filter(
    f => f.endsWith('.d.ts') || (/\.tsx?$/.test(f) && /declare\s+(?:global|module\s+['"])/.test(textOf(ctx, f))),
  )
  const files = [LOCK, 'ui/package.json', 'ui/tsconfig.json', ...LINT_GLOBALS, ...ambient]
  return digest(['lint', process.version, ...contents(ctx, files)])
}

function formatGlobal(ctx) {
  return digest(['format', process.version, ...contents(ctx, [LOCK, ...FORMAT_GLOBALS])])
}

function lintKey(ctx, global, file) {
  if (!ctx.lint.has(file)) {
    const files = closure(ctx, file)
    const hashes = files?.map(f => hashOf(ctx, f))
    const parts = () => files.map(f => (LINT_READ.test(f) ? `${f}=${hashOf(ctx, f)}` : f))
    ctx.lint.set(file, hashes?.includes(null) || !files ? null : digest([global, file, ...parts()]))
  }
  return ctx.lint.get(file)
}

function formatKey(ctx, global, file) {
  const hash = hashOf(ctx, file)
  return hash && digest([global, file, hash])
}

// A test that reads the disk without a DISK_INPUTS entry, or loads the processed stylesheet, has no key.
function alwaysRuns(ctx, test, deps) {
  const own = new Set([...TEST_GRAPHS, ...(DISK_INPUTS[test] ?? [])])
  for (const f of new Set([test, ...deps])) {
    if (own.has(f) || !SCRIPT_FILE.test(f)) continue
    const text = textOf(ctx, f) ?? ''
    if (!DISK_INPUTS[test] && f.startsWith('ui/src/') && READS_DISK.test(text)) return true
    if (STYLESHEET_IMPORT.test(text)) return true
  }
  return false
}

function testKey(ctx, global, test, deps) {
  if (!global) return null
  const files = [...new Set([test, ...deps])].sort()
  if (files.some(f => hashOf(ctx, f) === null)) return null
  const parts = [global, test, ...contents(ctx, files)]
  for (const dir of [...new Set(files.map(f => dirname(f)))].sort()) {
    const names = listing(ctx, dir)
    if (names === null) return null
    parts.push(`dir ${dir}`, names)
  }
  for (const f of files) {
    const globs = globsOf(ctx, f)
    if (globs === null) return null
    for (const matches of globs) parts.push(`glob ${f}`, ...matches)
  }
  const disk = DISK_INPUTS[test] ?? []
  if (disk.some(f => hashOf(ctx, f) === null)) return null
  return digest([...parts, 'disk', ...contents(ctx, disk)])
}

const okPath = (store, kind, key) => join(store, 'ok', kind, key.slice(0, 2), key)
const depsPath = (store, test) => join(store, 'deps', `${sha(test)}.json`)

function readJSON(path, fallback) {
  try {
    return JSON.parse(readFileSync(path, 'utf8'))
  } catch {
    return fallback
  }
}

// A temp file renamed into place: a parallel run never reads half a file.
function put(path, data) {
  mkdirSync(dirname(path), { recursive: true })
  const tmp = `${path}.${process.pid}.${randomBytes(4).toString('hex')}.tmp`
  writeFileSync(tmp, data)
  renameSync(tmp, path)
}

const has = path => statSync(path, { throwIfNoEntry: false }) !== undefined

const depSets = (store, test) => {
  const sets = readJSON(depsPath(store, test), [])
  return Array.isArray(sets) ? sets.filter(s => Array.isArray(s) && s.every(f => typeof f === 'string')) : []
}

function keyer(kind, ctx) {
  if (kind === 'lint') {
    const global = lintGlobal(ctx)
    return file => lintKey(ctx, global, file)
  }
  if (kind === 'format') {
    const global = formatGlobal(ctx)
    return file => formatKey(ctx, global, file)
  }
  throw new Error(`no keyer for ${kind}`)
}

// The files of kind without a green key; files are repo-relative.
export function select(kind, { repo, store, snap, files, env = process.env }) {
  const ctx = context(repo, snap)
  const run = []
  const keys = new Map()
  if (kind === 'test') {
    const global = testGlobal(ctx, env)
    for (const test of files) {
      const hit = depSets(store, test)
        .filter(deps => !alwaysRuns(ctx, test, deps))
        .map(deps => testKey(ctx, global, test, deps))
        .find(key => key && has(okPath(store, kind, key)))
      if (hit) keys.set(test, hit)
      else run.push(test)
    }
  } else {
    const key = keyer(kind, ctx)
    for (const file of files) {
      const k = key(file)
      if (k && has(okPath(store, kind, k))) keys.set(file, k)
      else run.push(file)
    }
  }
  return { run, cached: files.length - run.length, keys }
}

// Records a green key for each passed file; a test also needs the dependencies vitest recorded for it.
export function record(kind, { repo, store, snap, passed, deps = new Map(), env = process.env }) {
  const ctx = context(repo, snap)
  if (kind !== 'test') {
    const key = keyer(kind, ctx)
    for (const file of passed) {
      const k = key(file)
      if (k) put(okPath(store, kind, k), '')
    }
    return
  }
  const global = testGlobal(ctx, env)
  for (const test of passed) {
    const recorded = deps.get(test)
    if (!recorded) continue
    const set = [...new Set([test, ...recorded])].sort()
    if (alwaysRuns(ctx, test, set)) continue
    const key = testKey(ctx, global, test, set)
    if (!key) continue
    const same = s => s.length === set.length && s.every((f, i) => f === set[i])
    put(depsPath(store, test), JSON.stringify([set, ...depSets(store, test).filter(s => !same(s))].slice(0, DEP_SETS)))
    put(okPath(store, kind, key), '')
  }
}

// Each test file's recorded dependencies from vitest's cache, repo-relative; empty on a missing file or another version.
export function readVitestDeps(ui) {
  const out = new Map()
  const root = join(ui, 'node_modules', '.vite', 'vitest')
  const repo = dirname(ui)
  let dirs = []
  try {
    dirs = readdirSync(root)
  } catch {
    return out
  }
  for (const d of dirs) {
    const data = readJSON(join(root, d, 'dependencies.json'), null)
    if (data?.version !== DEPS_VERSION || typeof data.projects !== 'object') continue
    for (const project of Object.values(data.projects ?? {})) {
      const modules = Array.isArray(project?.modules) ? project.modules : []
      for (const [file, entry] of Object.entries(project?.files ?? {})) {
        if (!Array.isArray(entry?.deps)) continue
        const paths = entry.deps.map(i => modules[i]).filter(m => typeof m === 'string')
        out.set(
          repoPath(repo, resolve(ui, file)),
          paths.map(m => repoPath(repo, resolve(ui, m))),
        )
      }
    }
  }
  return out
}

// The files each tool would check on its own run over ui/, repo-relative.
export async function candidates(kind, { repo, snap }) {
  const ui = join(repo, 'ui')
  const files = uiFiles(snap)
  if (kind === 'test') return files.filter(f => TEST_FILE.test(f))
  if (kind === 'lint') {
    const { ESLint } = await import('eslint')
    const eslint = new ESLint({ cwd: ui })
    const out = []
    for (const f of files) if (await eslint.calculateConfigForFile(join(repo, f))) out.push(f)
    return out
  }
  const prettier = await import('prettier')
  const ignorePath = [join(ui, '.gitignore'), join(ui, '.prettierignore')]
  const out = []
  for (const f of files) {
    const info = await prettier.getFileInfo(join(repo, f), { ignorePath, resolveConfig: false })
    if (!info.ignored && info.inferredParser) out.push(f)
  }
  return out
}
