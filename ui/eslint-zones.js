import { readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'

const FEATURES_DIR = 'src/features'

// Feature name -> the features it needs, from src/api/needs.json, which `make ui-types` generates.
export function needsOfManifest() {
  const rows = JSON.parse(readFileSync(join(import.meta.dirname, 'src/api/needs.json'), 'utf8'))
  return Object.fromEntries(Object.entries(rows).map(([name, row]) => [name, row.needs]))
}

// A feature may import src/sdk, its own dir and the index.ts of its needs.
export function featureZones(needsOf) {
  const dirs = readdirSync(join(import.meta.dirname, FEATURES_DIR), { withFileTypes: true })
    .filter(d => d.isDirectory())
    .map(d => d.name)
  return dirs.map(name => ({
    target: `./${FEATURES_DIR}/${name}`,
    from: './src',
    except: ['./sdk', `./features/${name}`, ...(needsOf[name] ?? []).map(n => `./features/${n}/index.ts`)],
  }))
}

// Code outside the features reaches a feature only through its index.ts.
export function outsideZones() {
  const src = join(import.meta.dirname, 'src')
  const dirs = readdirSync(src, { withFileTypes: true })
    .filter(d => d.isDirectory() && d.name !== 'features')
    .map(d => `./src/${d.name}`)
  const features = readdirSync(join(import.meta.dirname, FEATURES_DIR), { withFileTypes: true })
    .filter(d => d.isDirectory())
    .map(d => `./${d.name}/index.ts`)
  return [{ target: dirs, from: `./${FEATURES_DIR}`, except: features }]
}
