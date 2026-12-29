// The line ceilings of ui/src, from app/internal/linecap/bounds.json; linecap.go words the same faults.
import { readFileSync, statSync } from 'node:fs'
import { dirname, join, relative, resolve, sep } from 'node:path'

const MAX = 1000
const BOUNDS = 'app/internal/linecap/bounds.json'

function load(root) {
  try {
    return JSON.parse(readFileSync(join(root, BOUNDS), 'utf8')).ui
  } catch (err) {
    if (err.code === 'ENOENT') return null
    throw err
  }
}

export function lineCapFaults(cwd, files) {
  const root = dirname(cwd)
  const ui = load(root)
  if (!ui) return []

  const faults = []
  for (const file of files) {
    const abs = resolve(cwd, file)
    const rel = relative(root, abs).split(sep).join('/')
    if (!/^ui\/src\/(?!api\/).*\.tsx?$/.test(rel) || !statSync(abs, { throwIfNoEntry: false })?.isFile()) continue

    const lines = readFileSync(abs, 'utf8').split('\n').length - 1
    const bound = ui.bounds[rel]
    if (bound === undefined && lines > MAX)
      faults.push(`${rel} has ${lines} lines, over ${MAX} and not in ${BOUNDS}; ${ui.unlisted}`)
    else if (bound !== undefined && lines > bound)
      faults.push(
        `${rel} has ${lines} lines, over its bound ${bound} in ${BOUNDS}; ${ui.move} and do not raise the bound, also when only the merge of two worktrees broke it`,
      )
  }
  return faults
}
