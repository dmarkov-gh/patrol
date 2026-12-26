// @vitest-environment node
// @ts-expect-error -- the UI has no @types/node
import { spawn, spawnSync } from 'node:child_process'
// @ts-expect-error -- the UI has no @types/node
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
// @ts-expect-error -- the UI has no @types/node
import { tmpdir } from 'node:os'
// @ts-expect-error -- the UI has no @types/node
import { join, resolve } from 'node:path'
import { afterEach, describe, expect, it, vi } from 'vitest'

declare const process: { cwd(): string; env: Record<string, string | undefined> }

type Tree = { treeRSS(psOutput: string, root: number): number }
type Step = { script: string; seconds: number; peak_mib?: number }

// vitest runs from ui/
const script = resolve(process.cwd(), 'check.mjs')
const rssModule = resolve(process.cwd(), 'check-rss.mjs')

const dirs: string[] = []
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true })
})

// Each script records its call and pid, then, but under FAKE_PASS, exits once two ps calls have listed it, so the
// first one's output is read. Under FAKE_PASS the test script reports its files green as vitest would; FAKE_VITEST
// (a JSON of per-file states and the run's unhandledErrors and reason) makes it report those and exit red.
const fakeNpm = `#!/usr/bin/env node
const fs = require('fs')
const path = require('path')
const name = process.argv[4]
const files = process.argv.slice(6)
fs.appendFileSync(__dirname + '/calls', name + ' ' + files.join(' ') + '\\n')
fs.appendFileSync(__dirname + '/order', 'start ' + name + '\\n')
process.on('exit', () => fs.appendFileSync(__dirname + '/order', 'end ' + name + '\\n'))
fs.writeFileSync(__dirname + '/pid-' + name, String(process.pid))
const pass = !!process.env.FAKE_PASS
const vitest = JSON.parse(process.env.FAKE_VITEST || '{"states":{},"unhandledErrors":0,"reason":"passed"}')
const finish = () => {
  console.log('output of ' + name)
  if (pass && name === 'test') {
    const rel = files.map(f => path.relative(process.cwd(), f))
    const entry = file => {
      const state = vitest.states[file] || 'passed'
      return { file, failed: state === 'failed', state, unhandledErrors: vitest.unhandledErrors, reason: vitest.reason }
    }
    fs.writeFileSync(process.env.PATROL_VITEST_JSON, JSON.stringify(rel.map(entry)))
    const modules = [...rel, 'src/a.ts']
    const recorded = Object.fromEntries(rel.map((f, i) => [f, { at: 0, deps: [i, rel.length] }]))
    const dir = 'node_modules/.vite/vitest/h'
    fs.mkdirSync(dir, { recursive: true })
    fs.writeFileSync(dir + '/dependencies.json', JSON.stringify({ version: 2, projects: { '': { modules, files: recorded } } }))
  }
  const testRed = process.env.FAKE_TEST_RED || process.env.FAKE_VITEST
  const red = (!pass && name === 'format:check') || (testRed && name === 'test')
  process.exitCode = red ? 1 : 0
}
const deadline = Date.now() + 10000
const wait = () => {
  let seen = ''
  try { seen = fs.readFileSync(__dirname + '/seen-' + name, 'utf8') } catch {}
  if (!pass && seen.length < 2 && Date.now() < deadline) return setTimeout(wait, 50)
  finish()
}
const hang = () => {
  if (!fs.existsSync(__dirname + '/release') && Date.now() < deadline + 20000) return setTimeout(hang, 50)
  console.log('output of ' + name)
  process.exitCode = 1
}
if (process.env.FAKE_HANG && name.startsWith('test')) {
  process.stderr.write('vitest file ')
  setTimeout(() => {
    process.stderr.write('done: src/a.test.ts\\n')
    hang()
  }, 100)
} else wait()
`

// The k-th script's tree is k*100+10 MiB when first listed and k MiB after.
const fakePs = `#!/usr/bin/env node
const fs = require('fs')
const names = ['typecheck', 'lint:files', 'format:check', 'test']
let rows = ''
names.forEach((name, i) => {
  let pid
  try { pid = fs.readFileSync(__dirname + '/pid-' + name, 'utf8') } catch { return }
  if (!pid) return
  let first = true
  try { first = fs.readFileSync(__dirname + '/seen-' + name, 'utf8') === '' } catch {}
  fs.appendFileSync(__dirname + '/seen-' + name, 'x')
  const k = i + 1
  rows += pid + ' 1 ' + (first ? k * 100 : k) * 1024 + '\\n'
  if (first) rows += (900000 + k) + ' ' + pid + ' ' + 10 * 1024 + '\\n'
})
process.stdout.write(rows)
process.exitCode = process.env.FAKE_PS_FAIL ? 1 : 0
`

// A repo whose ui/ holds one source, its tests and an ESLint config naming .ts files.
function fixture(tests = ['a.test.ts']) {
  const dir: string = mkdtempSync(join(tmpdir(), 'check-script-test-'))
  dirs.push(dir)
  const ui = join(dir, 'ui')
  mkdirSync(join(ui, 'src'), { recursive: true })
  writeFileSync(join(ui, 'eslint.config.js'), "export default [{ files: ['**/*.ts'] }]\n")
  writeFileSync(join(ui, 'src', 'a.ts'), 'export const a = 1\n')
  for (const t of tests) writeFileSync(join(ui, 'src', t), "import { a } from './a'\n")
  writeFileSync(join(dir, 'npm'), fakeNpm, { mode: 0o755 })
  writeFileSync(join(dir, 'ps'), fakePs, { mode: 0o755 })
  return dir
}

const options = (dir: string, env: Record<string, string>) => ({
  cwd: join(dir, 'ui'),
  env: {
    ...process.env,
    PATH: `${dir}:${process.env.PATH}`,
    PATROL_UI_STEPS_JSON: join(dir, 'steps.json'),
    PATROL_VITEST_JSON: join(dir, 'vitest.json'),
    PATROL_UI_CACHE: join(dir, 'store'),
    PATROL_MEMORY_GIB: '',
    ...env,
  },
})

const untimed = (out: string) => out.replace(/\d+\.\ds/g, 'Ns')

function check(dir: string, env: Record<string, string>) {
  const stepsFile = join(dir, 'steps.json')
  rmSync(join(dir, 'calls'), { force: true })
  rmSync(join(dir, 'order'), { force: true })
  for (const name of ['typecheck', 'lint:files', 'format:check', 'test']) {
    rmSync(join(dir, `pid-${name}`), { force: true })
    rmSync(join(dir, `seen-${name}`), { force: true })
  }
  const r = spawnSync('node', [script], { ...options(dir, env), encoding: 'utf8' })
  const steps: Step[] = JSON.parse(readFileSync(stepsFile, 'utf8'))
  const out = untimed(r.stdout)
  const status: number = r.status
  let calls: string[] = []
  try {
    calls = readFileSync(join(dir, 'calls'), 'utf8').trimEnd().split('\n')
  } catch {
    // no tool ran
  }
  return { status, out, steps, calls }
}

// Steps finish in any order, so their `finished` lines compare sorted.
function settled(out: string) {
  const lines = out.split('\n')
  const finished = lines.filter(l => l.startsWith('finished ')).sort()
  return [...finished, ...lines.filter(l => !l.startsWith('finished '))].join('\n')
}

describe('treeRSS', () => {
  it('sums a root and its descendants only', async () => {
    const { treeRSS }: Tree = await import(/* @vite-ignore */ rssModule)
    const ps = '  10 1 100\n 11 10 20\n 12 11 3\n 20 1 5000\n 21 20 7000\n'
    expect(treeRSS(ps, 10)).toBe(123)
    expect(treeRSS(ps, 99)).toBe(0)
  })
})

describe('check.mjs steps file', () => {
  const names = ['typecheck', 'lint', 'format', 'test']

  it('records each script with its own peak, and a failing ps changes only the peaks', { timeout: 60000 }, () => {
    const ok = check(fixture(), {})
    expect(ok.steps.map(s => s.script)).toEqual(names)
    expect(ok.steps.map(s => s.peak_mib)).toEqual([110, 210, 310, 410])
    for (const s of ok.steps) expect(s.seconds).toBeGreaterThan(0)
    expect(ok.status).toBe(1)
    expect(ok.out.trimEnd().split('\n').at(-1)).toBe('failed steps: format')
    expect(ok.calls.find(c => c.startsWith('lint:files'))?.split(' ')).toContain('src/a.ts')

    const failing = check(fixture(), { FAKE_PS_FAIL: '1' })
    expect(failing.steps.map(s => s.script)).toEqual(names)
    for (const s of failing.steps) expect(s).not.toHaveProperty('peak_mib')
    expect(failing.status).toBe(ok.status)
    expect(settled(failing.out)).toBe(settled(ok.out))
  })

  it('runs the scripts one after another under a memory limit, past a red one', { timeout: 60000 }, () => {
    const dir = fixture()
    const limited = check(dir, { PATROL_MEMORY_GIB: '4', FAKE_PASS: '1', FAKE_TEST_RED: '1' })
    expect(limited.status).toBe(1)
    const scripts = ['typecheck', 'lint:files', 'format:check', 'test']
    expect(readFileSync(join(dir, 'order'), 'utf8').trimEnd().split('\n')).toEqual(
      scripts.flatMap(s => [`start ${s}`, `end ${s}`]),
    )
  })

  it.each([
    { gib: '4', workers: false },
    { gib: '6', workers: true },
    { gib: '', workers: true },
    { gib: 'much', workers: true },
  ])('gives ESLint workers: $workers at PATROL_MEMORY_GIB "$gib"', { timeout: 60000 }, ({ gib, workers }) => {
    const dir = fixture(Array.from({ length: 50 }, (_, i) => `t${i}.test.ts`))
    const run = check(dir, { PATROL_MEMORY_GIB: gib, FAKE_PASS: '1' })
    const args = run.calls.find(c => c.startsWith('lint:files '))?.split(' ') ?? []
    expect(args).toContain('src/a.ts')
    expect(args.includes('--concurrency=2')).toBe(workers)
  })

  it('writes progress while a step still runs', { timeout: 60000 }, async () => {
    const dir = fixture()
    const child = spawn('node', [script], options(dir, { FAKE_HANG: '1' }))
    let out = ''
    child.stdout.on('data', (d: unknown) => (out += String(d)))
    const closed = new Promise(done => child.on('close', done))
    const progress = () => untimed(out).trimEnd().split('\n').sort()
    const early = [
      'finished format:check (Ns, exit 1)',
      'finished lint:files (Ns, exit 0)',
      'finished typecheck (Ns, exit 0)',
      'vitest file done: src/a.test.ts',
    ]
    await vi.waitFor(() => expect(progress()).toEqual(early), { timeout: 30000, interval: 50 })
    await new Promise(done => setTimeout(done, 1500))
    expect(progress()).toEqual(early)

    writeFileSync(join(dir, 'release'), '')
    await closed
    const summary = untimed(out)
    expect(summary).toContain('finished test (Ns, exit 1)\n')
    expect(summary).toContain('\nFAIL test (Ns, exit 1)\noutput of test\n')
    expect(summary.split('vitest file done: ')).toHaveLength(2)
  })

  it('runs no tool but typecheck once every file is green', { timeout: 120000 }, () => {
    const dir = fixture()
    // A red test run that names no failed file, as on an unhandled error, records no test.
    const red = check(dir, { FAKE_PASS: '1', FAKE_TEST_RED: '1' })
    expect(red.out.trimEnd().split('\n').at(-1)).toBe('failed steps: test')

    const first = check(dir, { FAKE_PASS: '1' })
    expect(first.status).toBe(0)
    expect(red.calls.map(c => c.split(' ')[0]).sort()).toEqual(['format:check', 'lint:files', 'test', 'typecheck'])
    expect(first.calls.map(c => c.split(' ')[0]).sort()).toEqual(['test', 'typecheck'])

    const again = check(dir, { FAKE_PASS: '1' })
    expect(again.status).toBe(0)
    expect(again.calls.map(c => c.split(' ')[0])).toEqual(['typecheck'])
    expect(again.steps.map(s => s.script)).toEqual(names)
    for (const step of ['lint', 'format', 'test'])
      expect(again.out).toMatch(new RegExp(`ok ${step} \\(Ns, \\d+ cached\\)`))
  })

  it.each([
    {
      name: 'records only passed files of a red run',
      run: { states: { 'src/a.test.ts': 'failed', 'src/b.test.ts': 'skipped' }, unhandledErrors: 0, reason: 'failed' },
      again: ['a.test.ts', 'b.test.ts'],
    },
    {
      name: 'records no test after unhandled errors',
      run: { states: { 'src/a.test.ts': 'failed' }, unhandledErrors: 1, reason: 'failed' },
      again: ['a.test.ts', 'b.test.ts', 'c.test.ts'],
    },
    {
      name: 'records no test after an interrupted run',
      run: { states: { 'src/a.test.ts': 'failed' }, unhandledErrors: 0, reason: 'interrupted' },
      again: ['a.test.ts', 'b.test.ts', 'c.test.ts'],
    },
  ])('$name', { timeout: 120000 }, ({ run, again }) => {
    const dir = fixture(['a.test.ts', 'b.test.ts', 'c.test.ts'])
    const red = check(dir, { FAKE_PASS: '1', FAKE_VITEST: JSON.stringify(run) })
    expect(red.out.trimEnd().split('\n').at(-1)).toBe('failed steps: test')

    const next = check(dir, { FAKE_PASS: '1' })
    const call = next.calls.find(c => c.startsWith('test ')) ?? ''
    const test = call.split(' ').slice(1)
    expect(test.map(f => f.split('/').at(-1)).sort()).toEqual(again)
  })
})
