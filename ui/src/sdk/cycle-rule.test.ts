// @vitest-environment node
import { Linter } from 'eslint'
import tseslint from 'typescript-eslint'
import { expect, test } from 'vitest'

import { cycleRule } from '../../eslint-cycle.js'

const SDK = 'src/sdk/index.ts'
const FILE = 'src/a.tsx'

function lint(code: string, sources: Record<string, string> = {}, file = FILE): string[] {
  const all = { [SDK]: "export { X } from '../a'", [file]: code, ...sources }
  const found = new Linter().verify(
    code,
    {
      files: ['**/*.{ts,tsx}'],
      languageOptions: { parser: tseslint.parser },
      plugins: { patrol: { rules: { cycle: cycleRule(all) } } },
      rules: { 'patrol/cycle': 'error' },
    },
    { filename: file },
  )
  return found.map(m => m.message)
}

const message = (name: string, module = SDK, file = FILE) =>
  `${file} reads ${name} from ${module} at module load; the two import each other`

test('reports a top-level read', () => {
  expect(lint("import { X } from './sdk'\nconst A = X")).toEqual([message('X')])
  expect(lint("import { X as Y } from './sdk'\nexport const A = [Y]")).toEqual([message('X')])
  expect(lint("import * as sdk from './sdk'\nclass A extends sdk.X {}")).toEqual([message('X')])
  const patrol = 'src/sdk/patrol.ts'
  const sources = { [patrol]: "export { X } from '../a'" }
  expect(lint("import { X } from './sdk/patrol'\nconst A = X as unknown", sources)).toEqual([message('X', patrol)])
})

test.each([
  ['an IIFE', 'const A = (() => X)()'],
  ['an inline map callback', 'const A = [1].map(() => X)'],
  ['an Array.from mapper', 'const A = Array.from([1], () => X)'],
  ['a local function called through another', 'function f() { return X }\nconst g = () => f()\ng()'],
  ['a local function passed to map', 'const f = () => X\n;[1].map(f)'],
  ['mutual recursion', 'function f() { g(); return X }\nfunction g() { f() }\ng()'],
  ['a constructed class field', 'class C { a = X }\nnew C()'],
  ['a constructed class constructor', 'class C { constructor() { X() } }\nnew C()'],
  ['a JSX element', 'const A = <X />'],
  ['a JSX member element', 'const A = <X.Y />'],
  ['a JSX element with a closing tag, once', 'const A = <X>a</X>'],
  ['a JSX member element with a closing tag, once', 'const A = <X.Y.Z>a</X.Y.Z>'],
  ['a static class field', 'class C { static a = X }'],
])('reports a read run at load: %s', (_, code) => {
  expect(lint(`import { X } from './sdk'\n${code}`)).toEqual([message('X')])
})

test.each([
  ['function and component bodies', 'function f() { return X }\nexport function C() { return <X /> }'],
  ['an uncalled arrow', 'export const f = () => X'],
  ['callbacks of other calls', 'lazy(() => X)\nmemo(() => <X />)\naddEventListener("a", () => X)'],
  ['methods and getters', 'export const o = { m() { return X }, get g() { return X } }'],
  ['fields of an unconstructed class', 'export class C { a = X\n m() { return X } }'],
  ['a local component in top-level JSX', 'function L() { return X }\nexport const a = <L />'],
  ['types', 'export type T = typeof X\nexport const a: X | typeof X | null = null'],
  ['a re-export', 'export { X }'],
  ['a shadowing name', 'export const a = [1].map(X => <X.Y />)'],
])('passes a deferred read: %s', (_, code) => {
  expect(lint(`import { X } from './sdk'\n${code}`)).toEqual([])
})

test('finds the cycle from the graph', () => {
  const code = "import { X } from './sdk'\nconst A = X"
  const through = (back: string) => ({ [SDK]: "export { X } from '../b'", 'src/b.ts': back })
  expect(lint(code, through("import './c'"))).toEqual([])
  expect(lint(code, { ...through("export { c } from './c'"), 'src/c.ts': "import './a'" })).toEqual([message('X')])
  const glob = "export const m = import.meta.glob(['./*.tsx', '!./*.test.tsx'], { eager: true })"
  expect(lint(code, through(glob))).toEqual([message('X')])
  expect(lint(code, through(glob.replace('true', 'false')))).toEqual([])
  expect(lint(code, through("import type { A } from './a'"))).toEqual([])
  expect(lint(code, through("import { type A } from './a'"))).toEqual([])
  expect(lint(code, through("export const a = () => import('./a')"))).toEqual([])
})
