// @vitest-environment node
// @ts-expect-error -- the UI has no @types/node
import { spawnSync } from 'node:child_process'
// @ts-expect-error -- the UI has no @types/node
import { copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
// @ts-expect-error -- the UI has no @types/node
import { tmpdir } from 'node:os'
// @ts-expect-error -- the UI has no @types/node
import { join, resolve } from 'node:path'
import { afterEach, describe, expect, it } from 'vitest'

declare const process: { cwd(): string; execPath: string }

// vitest runs from ui/
const ui = process.cwd()

const dirs: string[] = []
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true })
})

// A tree with the real oxlint config and an ESLint config that reports nothing, so a failure is oxlint's.
function fixture(sources: Record<string, string>) {
  const dir: string = mkdtempSync(join(tmpdir(), 'lint-oxlint-test-'))
  dirs.push(dir)
  mkdirSync(join(dir, 'src'))
  copyFileSync(resolve(ui, '.oxlintrc.json'), join(dir, '.oxlintrc.json'))
  const files = {
    'package.json': '{"type": "module"}',
    'tsconfig.json': '{"compilerOptions": {"strict": true, "noEmit": true, "jsx": "preserve"}, "include": ["src"]}',
    'eslint.config.js':
      "export default [{ files: ['**/*.{js,ts,tsx}'], languageOptions: { parserOptions: { ecmaFeatures: { jsx: true } } } }]",
    ...sources,
  }
  for (const [name, text] of Object.entries(files)) writeFileSync(join(dir, name), text)
  return dir
}

function lint(dir: string, ...files: string[]) {
  const run = spawnSync(process.execPath, [resolve(ui, 'lint.mjs'), ...files], { cwd: dir, encoding: 'utf8' })
  return { status: run.status, out: `${run.stdout}${run.stderr}` }
}

describe('lint.mjs', () => {
  it('fails on a rule that needs types and on a hooks rule', () => {
    const dir = fixture({
      'src/floating.ts': 'export function f() {\n  Promise.resolve(1)\n}\n',
      'src/hooks.tsx':
        "import { useState } from 'react'\n\nexport function C({ on }) {\n  if (on) useState(0)\n  return <p />\n}\n",
    })
    const { status, out } = lint(dir)
    expect(status).toBe(1)
    expect(out).toContain('no-floating-promises')
    expect(out).toContain('rules-of-hooks')
  })

  it('fails on a violation in a folder argument', () => {
    const dir = fixture({ 'src/floating.ts': 'export function f() {\n  Promise.resolve(1)\n}\n' })
    const { status, out } = lint(dir, 'src')
    expect(status).toBe(1)
    expect(out).toContain('no-floating-promises')
  })

  it('passes a list that holds nothing for oxlint', () => {
    const dir = fixture({ 'src/a.js': 'export const a = 1\n', 'src/bad.ts': 'Promise.resolve(1)\n' })
    expect(lint(dir, 'src/a.js')).toEqual({ status: 0, out: '' })
  })
})
