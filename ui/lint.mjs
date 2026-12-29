// `npm run lint`: oxlint for the rules that need types or React Compiler, then ESLint; both always run.
import { spawnSync } from 'node:child_process'
import { join } from 'node:path'

import { lineCapFaults } from './linecap.mjs'

const modules = join(import.meta.dirname, 'node_modules')
const oxlintBin = join(modules, 'oxlint', 'bin', 'oxlint')
const eslintBin = join(modules, 'eslint', 'bin', 'eslint.js')

const args = process.argv.slice(2)
const flags = args.filter(a => a.startsWith('--'))
const files = args.filter(a => !a.startsWith('--'))
// The config comes from the cwd and the tools from here; oxlint would look for tsgolint under the cwd.
const env = { ...process.env, OXLINT_TSGOLINT_PATH: join(modules, '.bin', 'tsgolint') }
const run = (bin, argv) => spawnSync(process.execPath, [bin, ...argv], { stdio: 'inherit', env }).status === 0

const forOxlint = files.filter(f => !/\.[cm]?js$/.test(f))
// oxlint given no path lints the whole cwd, so a list of .js files alone skips it.
const oxlintOk =
  (files.length > 0 && forOxlint.length === 0) ||
  run(oxlintBin, [
    '--config=.oxlintrc.json',
    '--type-aware',
    '--deny-warnings',
    '--format=stylish',
    '--no-error-on-unmatched-pattern',
    ...flags.filter(a => a === '--fix'),
    ...(files.length ? forOxlint : ['.']),
  ])
const eslintOk = run(eslintBin, ['--max-warnings=0', ...flags, ...(files.length ? files : ['.'])])

const long = lineCapFaults(process.cwd(), files)
for (const fault of long) console.error(fault)

process.exit(oxlintOk && eslintOk && long.length === 0 ? 0 : 1)
