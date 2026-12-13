// `node ui/stamp.mjs NAME CMD ARGS...` from the repo root: runs CMD unless a green stamp of NAME matches its inputs' key.
import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

const TREES = ['PATROL_TREE_ui', 'PATROL_TREE__claude', 'PATROL_TREE_cmux', 'PATROL_TREE_ROOT']
const FEATURE_DIRS = ['app/internal/features', 'app/internal/agents', 'local/features', '.claude', 'docs/ui']
const LOCKFILE = 'ui/package-lock.json'

const stampDir = () => process.env.PATROL_STAMP_DIR || 'ui/node_modules/.cache/stamps'
const stampFile = name => join(stampDir(), `${name}.json`)

function files(dir) {
  if (!existsSync(dir)) return []
  return readdirSync(dir, { recursive: true })
    .map(f => join(dir, String(f)))
    .filter(p => {
      try {
        return statSync(p).isFile()
      } catch {
        return false
      }
    })
    .sort()
}

// null: a tree key is empty (run outside make), so no stamp is used.
export function stampKey(env, root) {
  const hash = createHash('sha256').update(`${process.version}\0`)
  for (const t of TREES) {
    if (!env[t]) return null
    hash.update(`${t}=${env[t]}\0`)
  }

  hash.update(readFileSync(join(root, LOCKFILE))).update('\0')
  for (const dir of FEATURE_DIRS)
    for (const f of files(join(root, dir)))
      hash
        .update(f + '\0')
        .update(readFileSync(f))
        .update('\0')

  return hash.digest('hex')
}

export function readStamp(name) {
  try {
    return JSON.parse(readFileSync(stampFile(name), 'utf8'))
  } catch {
    return null
  }
}

export function writeStamp(name, key) {
  mkdirSync(stampDir(), { recursive: true })
  writeFileSync(stampFile(name), JSON.stringify({ key, at: new Date().toISOString() }))
}

function main(name, cmd) {
  const base = createKey(name)
  if (base) {
    const stamp = readStamp(name)
    const dist = name !== 'ui-bundle' || existsSync('app/internal/web/dist/index.html')
    if (stamp && stamp.key === base && dist) {
      console.log(`skip ${name}: green stamp ${base.slice(0, 8)} from ${stamp.at}`)
      return 0
    }
  }

  const res = spawnSync(cmd[0], cmd.slice(1), { stdio: 'inherit' })
  const code = res.status ?? 1
  if (base) {
    if (code === 0) writeStamp(name, base)
    else rmSync(stampFile(name), { force: true })
  }

  return code
}

function createKey(name) {
  const key = stampKey(process.env, '.')
  return key && createHash('sha256').update(name).update(key).digest('hex')
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const [name, ...cmd] = process.argv.slice(2)
  if (!name || !cmd.length) {
    console.error('usage: node ui/stamp.mjs NAME CMD ARGS...')
    process.exit(2)
  }

  process.exit(main(name, cmd))
}
