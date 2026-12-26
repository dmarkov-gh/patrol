// `npm run check`: the checks at once, a passed one as a line, a failed one's output last so a log's tail holds it.
// Only files without a green key in inputs.mjs's store; PATROL_MEMORY_GIB runs one at a time, ESLint without workers <6.
import { execFile, spawn } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, relative } from 'node:path'

import { treeRSS } from './check-rss.mjs'
import { candidates, readVitestDeps, record, select, snapshot, storeDir } from './inputs.mjs'

const ui = process.cwd()
const repo = dirname(ui)
const store = storeDir(process.env, ui)
const snap = snapshot(repo)
const uiPath = f => relative(ui, join(repo, f))

const pick = async kind => select(kind, { repo, store, snap, files: await candidates(kind, { repo, snap }) })
const [lint, format, test] = await Promise.all(['lint', 'format', 'test'].map(pick))

// `eslint` runs a worker per file batch; one or two files lint faster without.
const LINT_WORKERS_FROM = 50
const memory = /^[1-9]\d*$/.test(process.env.PATROL_MEMORY_GIB ?? '') ? Number(process.env.PATROL_MEMORY_GIB) : 0
const lintWorkers = lint.run.length >= LINT_WORKERS_FROM && !(memory && memory < 6)

const steps = [
  { name: 'typecheck', script: 'typecheck', args: [] },
  {
    name: 'lint',
    script: 'lint:files',
    sel: lint,
    args: [...(lintWorkers ? ['--concurrency=2'] : []), ...lint.run.map(uiPath)],
  },
  { name: 'format', script: 'format:check', sel: format, args: format.run.map(uiPath) },
  // An absolute path, as vitest takes a relative one for a substring of any test path.
  { name: 'test', script: 'test', sel: test, args: test.run.map(f => join(repo, f)) },
]

const ownTimes = process.env.PATROL_VITEST_JSON ? '' : join(mkdtempSync(join(tmpdir(), 'vitest-')), 'times.json')
const timesFile = process.env.PATROL_VITEST_JSON || ownTimes
// A file left by an earlier run would pass its files off as this run's.
writeFileSync(timesFile, '[]')

// The npm children still running, each with the largest RSS sum of its process tree in KiB.
const live = new Set()
let sampler
let timer
let sampling = true

function sample() {
  const roots = [...live]
  const next = () => {
    sampler = undefined
    if (sampling) timer = setTimeout(sample, 500)
  }
  try {
    sampler = execFile('ps', ['-A', '-o', 'pid=,ppid=,rss='], { maxBuffer: 16 << 20 }, (err, stdout) => {
      if (!err) for (const r of roots) r.peak = Math.max(r.peak, treeRSS(stdout, r.pid))
      next()
    })
  } catch {
    // a sandbox may refuse ps
    next()
  }
}

function stopSampling() {
  sampling = false
  clearTimeout(timer)
  sampler?.kill('SIGKILL')
  sampler?.stdout?.destroy()
  sampler?.stderr?.destroy()
}

// A test step's finished-file lines go out as they arrive, so a working run is not silent to the checks' idle limit.
function collect(stream, forward, keep) {
  if (!forward) return stream.on('data', keep)
  let rest = ''
  stream.setEncoding('utf8')
  stream.on('data', d => {
    const lines = (rest + d).split('\n')
    rest = lines.pop()
    for (const l of lines) {
      if (l.startsWith('vitest file done: ')) console.log(l)
      else keep(l + '\n')
    }
  })
  stream.on('end', () => keep(rest))
}

// A step whose files are all green spawns nothing: the tool without files would check everything.
const run = step =>
  new Promise(done => {
    const usage = { pid: 0, peak: 0 }
    if (step.sel && !step.sel.run.length) return done({ ...step, code: 0, out: '', usage, took: '0.0' })
    const start = Date.now()
    const env =
      step.name === 'test' ? { ...process.env, PATROL_VITEST_JSON: timesFile, PATROL_VITEST_DEPS: '1' } : process.env
    const child = spawn('npm', ['run', '--silent', step.script, ...(step.args.length ? ['--', ...step.args] : [])], {
      stdio: ['ignore', 'pipe', 'pipe'],
      env,
    })
    usage.pid = child.pid
    live.add(usage)
    let out = ''
    for (const stream of [child.stdout, child.stderr]) collect(stream, step.name === 'test', d => (out += d))
    child.on('exit', () => live.delete(usage))
    child.on('close', code => {
      const took = ((Date.now() - start) / 1000).toFixed(1)
      console.log(`finished ${step.script} (${took}s, exit ${code})`)
      done({ ...step, code, out, usage, took })
    })
  })

async function inTurn() {
  const done = []
  for (const step of steps) done.push(await run(step))
  return done
}

const running = memory ? inTurn() : Promise.all(steps.map(run))
sample()
const results = await running
stopSampling()
const failed = results.filter(r => r.code !== 0)

function vitestFiles() {
  try {
    const files = JSON.parse(readFileSync(timesFile, 'utf8'))
    return Array.isArray(files) ? files : []
  } catch {
    return []
  }
}

// A red lint or format run records nothing; a test run records its files of state passed, and none when an entry lacks
// the run facts, the run had unhandled errors or was interrupted, or it is red with no file failed.
function recordGreen() {
  for (const r of results.filter(r => r.sel?.run.length)) {
    if (r.name === 'test') {
      const files = vitestFiles().filter(f => f && typeof f.file === 'string')
      const facts = f =>
        typeof f.state === 'string' && typeof f.unhandledErrors === 'number' && typeof f.reason === 'string'
      if (!files.every(facts)) continue
      if (files.some(f => f.unhandledErrors > 0 || f.reason === 'interrupted')) continue
      if (r.code !== 0 && !files.some(f => f.state === 'failed')) continue
      const passed = files.filter(f => f.state === 'passed').map(f => relative(repo, join(ui, f.file)))
      record('test', { repo, store, snap, passed, deps: readVitestDeps(ui) })
    } else if (r.code === 0) record(r.name, { repo, store, snap, passed: r.sel.run })
  }
}

try {
  recordGreen()
} catch (err) {
  console.log(`no green results recorded: ${err.message}`)
}

function writeSteps(path) {
  const data = results.map(r => ({
    script: r.name,
    seconds: Number(r.took),
    ...(r.usage.peak ? { peak_mib: Math.max(1, Math.round(r.usage.peak / 1024)) } : {}),
  }))
  try {
    writeFileSync(path, JSON.stringify(data))
  } catch {
    // the times are optional
  }
}

if (process.env.PATROL_UI_STEPS_JSON) writeSteps(process.env.PATROL_UI_STEPS_JSON)

// vitest's Duration line and its 10 slowest files; a missing or unreadable times file leaves the Duration line alone.
function vitestTimes(out) {
  const lines = out.split('\n').filter(l => l.trim().startsWith('Duration'))
  const files = vitestFiles()
    .filter(f => typeof f?.duration === 'number')
    .sort((a, b) => b.duration - a.duration)
  for (const f of files.slice(0, 10))
    lines.push(`vitest slowest: ${f.file} environment ${f.environment}ms collect ${f.collect}ms tests ${f.tests}ms`)
  return lines.map(l => l.trim())
}

for (const r of results.filter(r => r.code === 0)) {
  console.log(`ok ${r.name} (${r.took}s${r.sel?.cached ? `, ${r.sel.cached} cached` : ''})`)
  if (r.name === 'test' && r.sel.run.length) for (const l of vitestTimes(r.out)) console.log(l)
}
if (ownTimes) rmSync(join(ownTimes, '..'), { recursive: true, force: true })
for (const r of failed) console.log(`\nFAIL ${r.name} (${r.took}s, exit ${r.code})\n${r.out.trimEnd()}`)
// patrol reruns the red vitest files when this last line names only the test step.
if (failed.length) console.log(`failed steps: ${failed.map(r => r.name).join(' ')}`)

process.exitCode = failed.length ? 1 : 0
