// @vitest-environment node
// @ts-expect-error -- the UI has no @types/node
import { spawnSync } from 'node:child_process'
// @ts-expect-error -- the UI has no @types/node
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
// @ts-expect-error -- the UI has no @types/node
import { tmpdir } from 'node:os'
// @ts-expect-error -- the UI has no @types/node
import { join, resolve } from 'node:path'
import { afterEach, describe, expect, it } from 'vitest'

declare const process: { cwd(): string; env: Record<string, string | undefined> }

type Stamp = { stampKey(env: Record<string, string | undefined>, root: string): string | null }

// vitest runs from ui/
const script = resolve(process.cwd(), 'stamp.mjs')

const TREES = ['PATROL_TREE_ui', 'PATROL_TREE__claude', 'PATROL_TREE_cmux', 'PATROL_TREE_ROOT']
const env = Object.fromEntries(TREES.map(t => [t, `${t}-1`]))

const dirs: string[] = []
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true })
})

function repo(): string {
  const root = mkdtempSync(join(tmpdir(), 'stamp-'))
  dirs.push(root)
  mkdirSync(join(root, 'ui'))
  mkdirSync(join(root, 'app/internal/features'), { recursive: true })
  writeFileSync(join(root, 'ui/package-lock.json'), '{}')
  writeFileSync(join(root, 'app/internal/features/a.go'), 'a')
  return root
}

async function key(root: string, e: Record<string, string | undefined> = env) {
  const { stampKey }: Stamp = await import(/* @vite-ignore */ script)
  return stampKey(e, root)
}

describe('stampKey', () => {
  it('is stable and changes with each keyed input', async () => {
    const root = repo()
    const base = await key(root)
    expect(base).toMatch(/^[0-9a-f]{64}$/)
    expect(await key(root)).toBe(base)

    for (const t of TREES) expect(await key(root, { ...env, [t]: 'other' })).not.toBe(base)

    writeFileSync(join(root, 'app/internal/features/a.go'), 'b')
    const edited = await key(root)
    expect(edited).not.toBe(base)

    mkdirSync(join(root, 'local/features'), { recursive: true })
    writeFileSync(join(root, 'local/features/x.go'), 'x')
    const local = await key(root)
    expect(local).not.toBe(edited)

    mkdirSync(join(root, '.claude/agents'), { recursive: true })
    writeFileSync(join(root, '.claude/agents/d.md'), 'x')
    const claude = await key(root)
    expect(claude).not.toBe(local)
    writeFileSync(join(root, '.claude/agents/d.md'), 'y')
    const claude2 = await key(root)
    expect(claude2).not.toBe(claude)

    mkdirSync(join(root, 'app/internal/agents'), { recursive: true })
    writeFileSync(join(root, 'app/internal/agents/agents.yml'), 'x')
    const agents = await key(root)
    expect(agents).not.toBe(claude2)
    writeFileSync(join(root, 'app/internal/agents/agents.yml'), 'y')
    const agents2 = await key(root)
    expect(agents2).not.toBe(agents)

    mkdirSync(join(root, 'docs/ui/pages'), { recursive: true })
    writeFileSync(join(root, 'docs/ui/pages/p.md'), 'x')
    expect(await key(root)).not.toBe(agents2)

    writeFileSync(join(root, 'ui/package-lock.json'), '{"a":1}')
    expect(await key(root)).not.toBe(local)
  })

  it('is null when a tree env is empty', async () => {
    const root = repo()
    for (const t of TREES) expect(await key(root, { ...env, [t]: '' })).toBeNull()
  })
})

describe('stamp.mjs', () => {
  function run(root: string, name: string, cmd: string[], e: Record<string, string> = env) {
    const res = spawnSync('node', [script, name, ...cmd], {
      cwd: root,
      encoding: 'utf8',
      env: { PATH: process.env.PATH, PATROL_STAMP_DIR: join(root, 'stamps'), ...e },
    })
    const out: string = res.stdout
    const code: number = res.status
    return { code, out }
  }
  const touch = (root: string) => ['sh', '-c', `echo x >> ${join(root, 'ran')}`]
  const runs = (root: string) =>
    existsSync(join(root, 'ran')) ? readFileSync(join(root, 'ran'), 'utf8').length / 2 : 0

  it('skips on a matching stamp, reruns on a changed input', () => {
    const root = repo()
    expect(run(root, 'ui-check', touch(root)).code).toBe(0)
    expect(runs(root)).toBe(1)

    const second = run(root, 'ui-check', touch(root))
    expect(second.out).toContain('skip ui-check: green stamp')
    expect(runs(root)).toBe(1)

    writeFileSync(join(root, 'app/internal/features/a.go'), 'changed')
    run(root, 'ui-check', touch(root))
    expect(runs(root)).toBe(2)
  })

  it('a failed run deletes the stamp', () => {
    const root = repo()
    run(root, 'ui-check', ['true'])
    expect(existsSync(join(root, 'stamps/ui-check.json'))).toBe(true)

    writeFileSync(join(root, 'app/internal/features/a.go'), 'changed')
    expect(run(root, 'ui-check', ['sh', '-c', 'exit 3']).code).toBe(3)
    expect(existsSync(join(root, 'stamps/ui-check.json'))).toBe(false)
  })

  it('runs ui-bundle without dist and uses no stamp without a tree env', () => {
    const root = repo()
    run(root, 'ui-bundle', touch(root))
    run(root, 'ui-bundle', touch(root))
    expect(runs(root)).toBe(2)

    mkdirSync(join(root, 'app/internal/web/dist'), { recursive: true })
    writeFileSync(join(root, 'app/internal/web/dist/index.html'), '')
    expect(run(root, 'ui-bundle', touch(root)).out).toContain('skip ui-bundle')
    expect(runs(root)).toBe(2)

    const bare = repo()
    run(bare, 'ui-check', touch(bare), { ...env, PATROL_TREE_ui: '' })
    run(bare, 'ui-check', touch(bare), { ...env, PATROL_TREE_ui: '' })
    expect(runs(bare)).toBe(2)
    expect(existsSync(join(bare, 'stamps'))).toBe(false)
  })
})
