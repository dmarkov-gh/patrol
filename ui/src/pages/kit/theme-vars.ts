import css from '../../index.css?raw'

type Vars = Record<string, string>

function varsOf(selector: string): Vars {
  const body = new RegExp(String.raw`(?:^|\n)${selector}\s*\{([^}]*)\}`).exec(css)?.[1] ?? ''
  return Object.fromEntries([...body.matchAll(/--([\w-]+):\s*([^;]+);/g)].map(m => [m[1], m[2].trim()]))
}

const light = varsOf(String.raw`:root`)
const dark = { ...light, ...varsOf(String.raw`\.dark`) }

// `var(--bg)` values resolve to the colour they point at.
const resolve = (vars: Vars, v: string): string => {
  const ref = /^var\(--([\w-]+)\)$/.exec(v)?.[1]
  return ref && vars[ref] ? resolve(vars, vars[ref]) : v
}

export const themeVar = (theme: 'dark' | 'light', name: string) => {
  const vars = theme === 'dark' ? dark : light
  return resolve(vars, vars[name.replace(/^--/, '')] ?? '')
}

export const keyframeNames = () => [...css.matchAll(/@keyframes ([\w-]+)/g)].map(m => m[1])
