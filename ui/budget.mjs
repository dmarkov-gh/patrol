// Fails when the entry or any JS chunk in assets/ outgrows its budget. Run by `make ui-bundle`, never by `vite build`,
// which start and reload run. Sizes are raw bytes, 1 kB = 1000 bytes like vite's.
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const ENTRY_KB = 450
const CHUNK_KB = 353
const BASE = '/patrol/'

const dist = resolve(process.argv[2] ?? join(dirname(fileURLToPath(import.meta.url)), '../app/internal/web/dist'))
const indexPath = join(dist, 'index.html')

const fail = (code, msg) => {
  console.error(msg)
  process.exit(code)
}

let html
try {
  html = readFileSync(indexPath, 'utf8')
} catch {
  fail(2, `budget: cannot read ${indexPath}`)
}

const attr = (tag, name) => new RegExp(`\\s${name}="([^"]*)"`).exec(tag)?.[1]
const tags = html.match(/<(?:script|link)\b[^>]*>/g) ?? []
const entryTag = tags.find(t => t.startsWith('<script') && attr(t, 'type') === 'module' && attr(t, 'src'))
if (!entryTag) fail(2, `budget: no entry <script type="module" src> in ${indexPath}`)

const rel = url => (url.startsWith(BASE) ? url.slice(BASE.length) : url.replace(/^\//, ''))
const entry = rel(attr(entryTag, 'src'))
const assetsDir = join(dist, 'assets')
let chunks
try {
  chunks = readdirSync(assetsDir)
    .filter(f => f.endsWith('.js'))
    .map(f => `assets/${f}`)
} catch {
  fail(2, `budget: cannot read ${assetsDir}`)
}

let over = 0
for (const file of new Set([entry, ...chunks])) {
  const path = join(dist, file)
  let bytes
  try {
    bytes = statSync(path).size
  } catch {
    fail(2, `budget: cannot read ${path}`)
  }
  const budget = file === entry ? ENTRY_KB : CHUNK_KB
  if (bytes > budget * 1000) {
    console.log(`${file}: ${(bytes / 1000).toFixed(1)} kB > ${budget} kB`)
    over++
  }
}
process.exit(over > 0 ? 1 : 0)
