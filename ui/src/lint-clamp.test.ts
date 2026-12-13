// @vitest-environment node
import { Linter } from 'eslint'
import tseslint from 'typescript-eslint'
import { expect, test } from 'vitest'

import { CLAMP_SELECTORS } from '../eslint-clamp.js'

function lint(code: string): number {
  return new Linter().verify(code, {
    languageOptions: { parser: tseslint.parser },
    rules: { 'no-restricted-syntax': ['error', ...CLAMP_SELECTORS] },
  }).length
}

// Joined at run time: the rule would report a literal of this file holding both.
const classes = (...names: string[]) => names.join(' ')
const literal = (value: string) => `const a = ${JSON.stringify(value)}`
const template = (value: string) => 'const a = `' + value + ' ${b}`'

test('reports a clamp with a display utility', () => {
  const bad = [
    classes('line-clamp-2', 'block'),
    classes('flex', 'min-w-0', 'line-clamp-1'),
    classes('line-clamp-[3]', '@3xl:inline-block'),
    classes('hover:line-clamp-(--n)', 'grid'),
  ]
  for (const value of bad) {
    expect(lint(literal(value)), value).toBe(1)
    expect(lint(template(value)), value).toBe(1)
  }
  expect(lint(template(classes('line-clamp-2', '\n  inline-flex')))).toBe(1)
})

test('passes a clamp beside non-display classes', () => {
  const good = [
    classes('line-clamp-2', 'flex-1', 'min-w-0', 'hidden', 'inline-code'),
    classes('line-clamp-none', 'block'),
  ]
  for (const value of good) {
    expect(lint(literal(value)), value).toBe(0)
    expect(lint(template(value)), value).toBe(0)
  }
})
