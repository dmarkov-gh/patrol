// `npm run format:check [FILE…]`: Prettier's check, printing a unified diff per unformatted file.
import { spawnSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

const prettier = fileURLToPath(new URL('node_modules/prettier/bin/prettier.cjs', import.meta.url))
const exec = (command, args, input) => spawnSync(command, args, { encoding: 'utf8', input, maxBuffer: 1 << 28 })

function fail(r) {
  process.stderr.write(r.stderr || `${r.error?.message ?? `exit ${r.status}`}\n`)
  return 2
}

function printDiffs(names) {
  const dir = mkdtempSync(join(tmpdir(), 'format-check-'))
  try {
    const formatted = join(dir, 'formatted')
    for (const name of names) {
      const text = exec(process.execPath, [prettier, '--stdin-filepath', name], readFileSync(name))
      if (text.status !== 0) return fail(text)
      writeFileSync(formatted, text.stdout)
      const diff = exec('diff', ['-u', '--label', name, '--label', name, name, formatted])
      if (diff.status !== 1) return fail(diff)
      process.stdout.write(diff.stdout)
    }
    return 1
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
}

// The given files, else the whole dir; a listed file .prettierignore names is skipped.
function check(files) {
  const list = exec(process.execPath, [prettier, '--list-different', ...(files.length ? files : ['.'])])
  if (list.status === 0) return 0
  const names = list.stdout?.split('\n').filter(Boolean) ?? []
  // A config error also exits 1, with no names.
  return list.status === 1 && names.length ? printDiffs(names) : fail(list)
}

process.exitCode = check(process.argv.slice(2))
