// One-off: runs each test file alone with coverage and lists files whose covered lines, minus lines most test files
// cover through shared imports, are a subset of another file's. Not part of `check`.
import { spawn } from 'node:child_process'
import { mkdtempSync, readdirSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = dirname(fileURLToPath(import.meta.url))
const PARALLEL = 2
const SHARED_SHARE = 0.5

const testFiles = () =>
  readdirSync(join(ROOT, 'src'), { recursive: true })
    .filter(f => /\.test\.tsx?$/.test(f))
    .map(f => join('src', f))
    .sort()

const TAIL = 4000

const vitestOnce = (file, dir) =>
  new Promise((ok, fail) => {
    const args = [
      join(ROOT, 'node_modules/vitest/vitest.mjs'),
      'run',
      file,
      '--testTimeout=30000',
      '--coverage.enabled',
      '--coverage.provider=v8',
      '--coverage.reporter=json',
      `--coverage.reportsDirectory=${dir}`,
    ]
    const p = spawn(process.execPath, args, { cwd: ROOT, stdio: ['ignore', 'pipe', 'pipe'] })
    let out = ''
    p.stdout.on('data', d => (out += d))
    p.stderr.on('data', d => (out += d))
    p.on('close', code => (code === 0 ? ok() : fail(new Error(`${file}: vitest exit ${code}\n${out.slice(-TAIL)}`))))
  })

// One retry per file.
const runVitest = async (file, dir) => {
  try {
    await vitestOnce(file, dir)
  } catch {
    await vitestOnce(file, dir)
  }
}

// Covered lines of one test file's run as `src-file:line` (a statement with hits > 0).
export async function runCoverage(file, tmp) {
  const dir = mkdtempSync(join(tmp, 'cov-'))
  await runVitest(file, dir)
  const cov = JSON.parse(readFileSync(join(dir, 'coverage-final.json'), 'utf8'))
  const lines = new Set()
  for (const [path, data] of Object.entries(cov)) {
    const rel = relative(ROOT, resolve(path))
    for (const [id, hits] of Object.entries(data.s)) {
      if (hits > 0) lines.add(`${rel}:${data.statementMap[id].start.line}`)
    }
  }
  return lines
}

// Drops every line covered by more than half of the test files.
export function subtractShared(sets) {
  const count = new Map()
  for (const s of sets.values()) for (const l of s) count.set(l, (count.get(l) ?? 0) + 1)
  const limit = sets.size * SHARED_SHARE
  const out = new Map()
  for (const [f, s] of sets) out.set(f, new Set([...s].filter(l => count.get(l) <= limit)))
  return out
}

const subset = (a, b) => [...a].every(l => b.has(l))

// `sets` is the subtracted map; a is listed when its lines are within b's, one pair for equal sets.
export function findCandidates(sets) {
  const files = [...sets.keys()].sort()
  const out = []
  for (const a of files) {
    const sa = sets.get(a)
    let cover = null
    for (const b of files) {
      if (a === b) continue
      const sb = sets.get(b)
      if (!subset(sa, sb)) continue
      if (sa.size === sb.size && b < a) continue
      if (!cover || sb.size < sets.get(cover).size) cover = b
    }
    if (cover) out.push({ file: a, coveredBy: cover, lines: sa.size })
  }
  return out
}

async function main() {
  const files = testFiles()
  const tmp = mkdtempSync(join(tmpdir(), 'overlap-'))
  const sets = new Map()
  let next = 0
  try {
    const worker = async () => {
      while (next < files.length) {
        const f = files[next++]
        sets.set(f, await runCoverage(f, tmp))
        console.error(`[${sets.size}/${files.length}] ${f}`)
      }
    }
    await Promise.all(Array.from({ length: PARALLEL }, worker))
  } finally {
    rmSync(tmp, { recursive: true, force: true })
  }
  const found = findCandidates(subtractShared(sets))
  for (const c of found) console.log(`${c.file} ⊆ ${c.coveredBy} (${c.lines} lines)`)
  console.log(`${found.length} candidates of ${files.length} test files`)
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  main().catch(e => {
    console.error(e.message)
    process.exit(1)
  })
}
