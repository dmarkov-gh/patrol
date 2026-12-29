// @vitest-environment node
// @ts-expect-error -- the UI has no @types/node
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
// @ts-expect-error -- the UI has no @types/node
import { tmpdir } from 'node:os'
// @ts-expect-error -- the UI has no @types/node
import { dirname, join, resolve } from 'node:path'
import { afterEach, beforeAll, describe, expect, it } from 'vitest'

declare const process: { cwd(): string }

type Kind = 'test' | 'lint' | 'format'
type Snap = Map<string, string>
type Args = { repo: string; store: string; snap: Snap }
type Inputs = {
  snapshot(repo: string): Snap
  select(kind: Kind, args: Args & { files: string[]; env?: Record<string, string> }): { run: string[]; cached: number }
  record(
    kind: Kind,
    args: Args & { passed: string[]; deps?: Map<string, string[]>; env?: Record<string, string> },
  ): void
  readVitestDeps(ui: string): Map<string, string[]>
}

// vitest runs from ui/
const modulePath = resolve(process.cwd(), 'inputs.mjs')
let inputs: Inputs
beforeAll(async () => {
  inputs = await import(/* @vite-ignore */ modulePath)
})

const dirs: string[] = []
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true })
})

const temp = () => {
  const d = mkdtempSync(join(tmpdir(), 'inputs-script-test-'))
  dirs.push(d)
  return d
}

function write(repo: string, files: Record<string, string | null>) {
  for (const [f, text] of Object.entries(files)) {
    const path = join(repo, f)
    if (text === null) rmSync(path, { force: true })
    else {
      mkdirSync(dirname(path), { recursive: true })
      writeFileSync(path, text)
    }
  }
}

const TREE = {
  'ui/package-lock.json': '{}\n',
  'ui/eslint.config.js': 'export default []\n',
  'ui/.prettierrc': '{}\n',
  'ui/src/a.ts': 'export const a = 1\n',
  'ui/src/b.ts': 'export const b = 1\n',
  'ui/src/a.test.ts': "import { a } from './a'\n",
  'ui/src/t.ts': 'export type T = number\n',
  'ui/src/u.ts': "import type { T } from './t'\nexport const u: T = 1\n",
  'ui/src/g.ts': "export const pages = import.meta.glob(['./pages/*.ts', './pages/*.md'])\n",
  'ui/src/pages/x.ts': 'export const x = 1\n',
  'ui/src/pages/x.md': '# x\n',
  'ui/src/g.test.ts': "import { pages } from './g'\n",
  'ui/src/disk.test.ts': "import { readFileSync } from 'node:fs'\n",
  'ui/budget.mjs': 'export const BUDGET = 1\n',
  'ui/src/lib/budget.test.ts': "import source from '../../budget.mjs?raw'\n",
}

const TESTS = ['ui/src/a.test.ts', 'ui/src/g.test.ts', 'ui/src/disk.test.ts', 'ui/src/lib/budget.test.ts']
const DEPS = new Map([
  ['ui/src/a.test.ts', ['ui/src/a.ts']],
  ['ui/src/g.test.ts', ['ui/src/g.ts', 'ui/src/pages/x.ts']],
  ['ui/src/disk.test.ts', []],
  ['ui/src/lib/budget.test.ts', []],
])
const SOURCES = ['ui/src/a.ts', 'ui/src/b.ts', 'ui/src/t.ts', 'ui/src/u.ts', 'ui/src/g.ts']
const FILES: Record<Kind, string[]> = { test: TESTS, lint: SOURCES, format: SOURCES }

// A repo with every file green in a fresh store.
function green(repo = temp(), store = join(temp(), 'store')) {
  write(repo, TREE)
  const snap = inputs.snapshot(repo)
  for (const kind of ['lint', 'format'] as const) inputs.record(kind, { repo, store, snap, passed: FILES[kind] })
  inputs.record('test', { repo, store, snap, passed: TESTS, deps: DEPS })
  return { repo, store }
}

function selected(repo: string, store: string, kind: Kind, files = FILES[kind]) {
  return inputs.select(kind, { repo, store, snap: inputs.snapshot(repo), files }).run
}

describe('inputs.mjs keys', () => {
  it('reruns a test whose import changed and no other', () => {
    const { repo, store } = green()
    expect(selected(repo, store, 'test')).toEqual(['ui/src/disk.test.ts'])
    write(repo, { 'ui/src/b.ts': 'export const b = 2\n' })
    expect(selected(repo, store, 'test')).toEqual(['ui/src/disk.test.ts'])
    write(repo, { 'ui/src/a.ts': 'export const a = 2\n' })
    expect(selected(repo, store, 'test')).toEqual(['ui/src/a.test.ts', 'ui/src/disk.test.ts'])
  })

  it.each([
    ['added', { 'ui/src/pages/y.ts': 'export const y = 1\n' }],
    ['deleted', { 'ui/src/pages/x.ts': null }],
  ])('reruns a test when a glob match is %s', (_, change) => {
    const { repo, store } = green()
    write(repo, change)
    expect(selected(repo, store, 'test', ['ui/src/g.test.ts'])).toEqual(['ui/src/g.test.ts'])
  })

  it('reruns a test on a change of its declared disk input; one reading the disk undeclared always runs', () => {
    const { repo, store } = green()
    expect(selected(repo, store, 'test', ['ui/src/lib/budget.test.ts'])).toEqual([])
    write(repo, { 'ui/budget.mjs': 'export const BUDGET = 2\n' })
    expect(selected(repo, store, 'test', ['ui/src/lib/budget.test.ts'])).toEqual(['ui/src/lib/budget.test.ts'])
    expect(selected(repo, store, 'test', ['ui/src/disk.test.ts'])).toEqual(['ui/src/disk.test.ts'])
  })

  it('relints the importer of a changed type-only import, and formats only the changed file', () => {
    const { repo, store } = green()
    write(repo, { 'ui/src/t.ts': 'export type T = string\n' })
    expect(selected(repo, store, 'lint')).toEqual(['ui/src/t.ts', 'ui/src/u.ts'])
    expect(selected(repo, store, 'format')).toEqual(['ui/src/t.ts'])
  })

  it('keeps the lint key on an edited non-script glob match', () => {
    const { repo, store } = green()
    write(repo, { 'ui/src/pages/x.md': '# changed\n' })
    expect(selected(repo, store, 'lint')).toEqual([])
    write(repo, { 'ui/src/pages/y.md': '# y\n' })
    expect(selected(repo, store, 'lint')).toEqual(['ui/src/g.ts'])
  })

  it('keeps the lint keys on an unrelated new file', () => {
    const { repo, store } = green()
    write(repo, { 'ui/src/new.ts': 'export const n = 1\n', 'ui/src/other/new.ts': 'export const n = 1\n' })
    expect(selected(repo, store, 'lint')).toEqual([])
  })

  it('relints the importer when a new file takes over its import', () => {
    const repo = temp()
    write(repo, {
      'ui/tsconfig.json': '{"compilerOptions": {"module": "esnext", "moduleResolution": "bundler"}}\n',
      'ui/src/v.ts': "import './w'\n",
      'ui/src/w/index.ts': 'export const w = 1\n',
    })
    const { store } = green(repo)
    inputs.record('lint', { repo, store, snap: inputs.snapshot(repo), passed: ['ui/src/v.ts'] })
    expect(selected(repo, store, 'lint', ['ui/src/v.ts'])).toEqual([])
    write(repo, { 'ui/src/w.ts': 'export const w = 1\n' })
    expect(selected(repo, store, 'lint', ['ui/src/v.ts'])).toEqual(['ui/src/v.ts'])
  })

  it.each([
    ['ui/package-lock.json', ['test', 'lint', 'format']],
    ['ui/eslint.config.js', ['lint']],
    ['ui/lint.mjs', ['lint']],
    ['ui/.oxlintrc.json', ['lint']],
    ['ui/.prettierrc', ['format']],
    ['ui/inputs.mjs', ['test', 'lint', 'format']],
    ['ui/format-check.mjs', ['format']],
  ] as const)('rechecks every file of a kind on a change of %s', (file, kinds) => {
    const { repo, store } = green()
    write(repo, { [file]: '{"changed": true}\n' })
    for (const kind of kinds) {
      const all = kind === 'test' ? TESTS : FILES[kind]
      expect(selected(repo, store, kind)).toEqual(all)
    }
  })

  it('records nothing for a file that did not pass', () => {
    const repo = temp()
    const store = join(temp(), 'store')
    write(repo, TREE)
    const snap = inputs.snapshot(repo)
    inputs.record('test', { repo, store, snap, passed: ['ui/src/g.test.ts'], deps: DEPS })
    inputs.record('lint', { repo, store, snap, passed: ['ui/src/a.ts'] })
    expect(selected(repo, store, 'test', ['ui/src/a.test.ts', 'ui/src/g.test.ts'])).toEqual(['ui/src/a.test.ts'])
    expect(selected(repo, store, 'lint', ['ui/src/a.ts', 'ui/src/b.ts'])).toEqual(['ui/src/b.ts'])
    expect(existsSync(join(store, 'ok', 'format'))).toBe(false)
  })

  it('hits from another worktree of the same content', () => {
    const { store } = green()
    const other = temp()
    write(other, TREE)
    expect(selected(other, store, 'test')).toEqual(['ui/src/disk.test.ts'])
    expect(selected(other, store, 'lint')).toEqual([])
    expect(selected(other, store, 'format')).toEqual([])
  })

  it('reads vitest recorded dependencies repo-relative', () => {
    const repo = temp()
    const record = {
      version: 2,
      projects: {
        '': { modules: ['src/a.test.ts', 'src/a.ts', '../docs/x.md'], files: { 'src/a.test.ts': { deps: [0, 1, 2] } } },
      },
    }
    write(repo, { 'ui/node_modules/.vite/vitest/h/dependencies.json': JSON.stringify(record) })
    expect(inputs.readVitestDeps(join(repo, 'ui'))).toEqual(
      new Map([['ui/src/a.test.ts', ['ui/src/a.test.ts', 'ui/src/a.ts', 'docs/x.md']]]),
    )
    write(repo, { 'ui/node_modules/.vite/vitest/h/dependencies.json': JSON.stringify({ ...record, version: 3 }) })
    expect(inputs.readVitestDeps(join(repo, 'ui')).size).toBe(0)
  })
})
