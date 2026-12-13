// @vitest-environment node
// @ts-expect-error -- the UI has no @types/node
import { spawnSync } from 'node:child_process'
// @ts-expect-error -- the UI has no @types/node
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
// @ts-expect-error -- the UI has no @types/node
import { tmpdir } from 'node:os'
// @ts-expect-error -- the UI has no @types/node
import { join, resolve } from 'node:path'
import { afterEach, describe, expect, it } from 'vitest'

import source from '../../budget.mjs?raw'

declare const process: { cwd(): string }

// vitest runs from ui/
const script = resolve(process.cwd(), 'budget.mjs')
const constant = (name: string) => Number(new RegExp(`const ${name} = (\\d+)`).exec(source)?.[1])
const ENTRY_KB = constant('ENTRY_KB')
const CHUNK_KB = constant('CHUNK_KB')

const dirs: string[] = []
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true })
})

function fixture(entryKB: number, chunkKB: number, lazyKB = 1): string {
  const dir = mkdtempSync(join(tmpdir(), 'budget-'))
  dirs.push(dir)
  mkdirSync(join(dir, 'assets'))
  writeFileSync(
    join(dir, 'index.html'),
    `<html><head>
<script type="module" crossorigin src="/patrol/assets/index-AAA.js"></script>
<link rel="modulepreload" crossorigin href="/patrol/assets/react-BBB.js">
<link rel="modulepreload" crossorigin href="/patrol/assets/small-CCC.js">
<link rel="stylesheet" crossorigin href="/patrol/assets/index-DDD.css">
</head><body></body></html>`,
  )
  writeFileSync(join(dir, 'assets/index-AAA.js'), 'x'.repeat(entryKB * 1000))
  writeFileSync(join(dir, 'assets/react-BBB.js'), 'x'.repeat(chunkKB * 1000))
  writeFileSync(join(dir, 'assets/small-CCC.js'), 'x'.repeat(1000))
  writeFileSync(join(dir, 'assets/lazy-EEE.js'), 'x'.repeat(lazyKB * 1000))
  return dir
}

const run = (dir: string) => spawnSync('node', [script, dir], { encoding: 'utf8' })

describe('budget', () => {
  it('passes a fixture under budget', () => {
    const r = run(fixture(ENTRY_KB, CHUNK_KB))
    expect(r.status).toBe(0)
    expect(r.stdout + r.stderr).toBe('')
  })

  it('fails an entry over ENTRY_KB', () => {
    const r = run(fixture(ENTRY_KB + 1, CHUNK_KB))
    expect(r.status).toBe(1)
    expect(r.stdout).toContain(`assets/index-AAA.js: ${(ENTRY_KB + 1).toFixed(1)} kB > ${ENTRY_KB} kB`)
    expect(r.stdout).not.toContain('react-BBB')
  })

  it('fails a preloaded chunk over CHUNK_KB', () => {
    const r = run(fixture(ENTRY_KB, CHUNK_KB + 1))
    expect(r.status).toBe(1)
    expect(r.stdout).toContain(`assets/react-BBB.js: ${(CHUNK_KB + 1).toFixed(1)} kB > ${CHUNK_KB} kB`)
    expect(r.stdout).not.toContain('index-AAA')
    expect(r.stdout).not.toContain('small-CCC')
  })

  it('fails a lazy chunk over CHUNK_KB', () => {
    const r = run(fixture(ENTRY_KB, CHUNK_KB, CHUNK_KB + 1))
    expect(r.status).toBe(1)
    expect(r.stdout).toContain(`assets/lazy-EEE.js: ${(CHUNK_KB + 1).toFixed(1)} kB > ${CHUNK_KB} kB`)
    expect(r.stdout).not.toContain('index-AAA')
    expect(r.stdout).not.toContain('react-BBB')
    expect(r.stdout).not.toContain('small-CCC')
  })

  it('reports a missing index.html', () => {
    const dir = fixture(1, 1)
    rmSync(join(dir, 'index.html'))
    const r = run(dir)
    expect(r.status).toBe(2)
    expect(r.stderr).toContain(join(dir, 'index.html'))
  })
})
