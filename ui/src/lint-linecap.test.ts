// @vitest-environment node
// @ts-expect-error -- the UI has no @types/node
import { spawnSync } from 'node:child_process'
// @ts-expect-error -- the UI has no @types/node
import { copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
// @ts-expect-error -- the UI has no @types/node
import { tmpdir } from 'node:os'
// @ts-expect-error -- the UI has no @types/node
import { dirname, join, resolve } from 'node:path'
import { afterEach, describe, expect, it } from 'vitest'

declare const process: { cwd(): string; execPath: string }

// vitest runs from ui/
const ui = process.cwd()

const dirs: string[] = []
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true })
})

// A repo root with bounds.json and a ui dir whose ESLint config reports nothing.
function fixture() {
  const root: string = mkdtempSync(join(tmpdir(), 'lint-linecap-test-'))
  dirs.push(root)
  const files = {
    'app/internal/linecap/bounds.json': JSON.stringify({
      ui: { unlisted: 'split the file', move: 'move the code', bounds: {} },
    }),
    'ui/package.json': '{"type": "module"}',
    'ui/tsconfig.json': '{"compilerOptions": {"strict": true, "noEmit": true}, "include": ["src"]}',
    'ui/eslint.config.js': "export default [{ files: ['**/*.{js,ts,tsx}'] }]",
    'ui/src/long.js': '',
    'ui/src/long.ts': `export const a = 1\n${'\n'.repeat(1000)}`,
    'ui/src/short.ts': `export const b = 1\n${'\n'.repeat(999)}`,
  }
  for (const [name, text] of Object.entries(files)) {
    mkdirSync(dirname(join(root, name)), { recursive: true })
    writeFileSync(join(root, name), text)
  }
  copyFileSync(resolve(ui, '.oxlintrc.json'), join(root, 'ui', '.oxlintrc.json'))
  return join(root, 'ui')
}

function lint(dir: string, file: string) {
  const run = spawnSync(process.execPath, [resolve(ui, 'lint.mjs'), file], { cwd: dir, encoding: 'utf8' })
  return { status: run.status, out: `${run.stdout}${run.stderr}` }
}

describe('lint.mjs line bounds', () => {
  it('fails on a file over its bound with the advice, and passes one within it', () => {
    const dir = fixture()
    const long = lint(dir, 'src/long.ts')
    expect(long.status).toBe(1)
    expect(long.out).toContain('ui/src/long.ts has 1001 lines')
    expect(long.out).toContain('split the file')
    expect(lint(dir, 'src/short.ts')).toEqual({ status: 0, out: '' })
  })
})
