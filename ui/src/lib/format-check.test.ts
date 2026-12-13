// @vitest-environment node
// @ts-expect-error -- the UI has no @types/node
import { spawnSync } from 'node:child_process'
// @ts-expect-error -- the UI has no @types/node
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
// @ts-expect-error -- the UI has no @types/node
import { tmpdir } from 'node:os'
// @ts-expect-error -- the UI has no @types/node
import { join, resolve } from 'node:path'
import { afterEach, describe, expect, it } from 'vitest'

declare const process: { cwd(): string }

// vitest runs from ui/
const script = resolve(process.cwd(), 'format-check.mjs')

const dirs: string[] = []
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true })
})

function fixture(files: Record<string, string>): string {
  const dir = mkdtempSync(join(tmpdir(), 'format-check-test-'))
  dirs.push(dir)
  for (const [name, text] of Object.entries(files)) writeFileSync(join(dir, name), text)
  return dir
}

const run = (dir: string, ...args: string[]) => spawnSync('node', [script, ...args], { cwd: dir, encoding: 'utf8' })

describe('format-check', () => {
  it('passes formatted files', () => {
    const r = run(
      fixture({ 'package.json': '{\n  "name": "a"\n}\n', 'a.js': 'const a = 1;\n' }),
      'package.json',
      'a.js',
    )
    expect(r.status).toBe(0)
    expect(r.stdout + r.stderr).toBe('')
  })

  it('checks only the listed files', () => {
    const dir = fixture({ 'a.js': 'const a = 1;\n', 'b.js': 'const b   =  1\n' })
    expect(run(dir, 'a.js').status).toBe(0)
    expect(run(dir).status).toBe(1)
  })

  it('skips an ignored listed file', () => {
    const r = run(fixture({ '.prettierignore': 'b.js\n', 'b.js': 'const b   =  1\n' }), 'b.js')
    expect(r.status).toBe(0)
  })

  it('prints a diff for each unformatted file', () => {
    const files = { 'package.json': '{"name":"a"}\n', 'a.js': 'const a   =  1\n' }
    const dir = fixture(files)
    const r = run(dir, 'package.json', 'a.js')
    expect(r.status).toBe(1)
    expect(r.stdout).toMatch(
      /--- package\.json\n\+\+\+ package\.json\n@@.*\n-\{"name":"a"\}\n\+\{\n\+ {2}"name": "a"\n\+\}\n/,
    )
    expect(r.stdout).toMatch(/--- a\.js\n\+\+\+ a\.js\n@@.*\n-const a {3}= {2}1\n\+const a = 1;\n/)
    for (const [name, text] of Object.entries(files)) expect(readFileSync(join(dir, name), 'utf8')).toBe(text)
  })

  it('reports a Prettier error', () => {
    const r = run(fixture({ 'bad.js': 'const = \n' }), 'bad.js')
    expect(r.status).toBe(2)
    expect(r.stderr).toContain('bad.js')
    expect(r.stderr).toContain('SyntaxError')
  })
})
