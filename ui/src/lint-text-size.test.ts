// @vitest-environment node
import { Linter } from 'eslint'
import tseslint from 'typescript-eslint'
import { expect, test } from 'vitest'

import { TEXT_SIZE_SELECTORS } from '../eslint-text-size.js'

function lint(code: string): number {
  return new Linter().verify(code, {
    languageOptions: { parser: tseslint.parser },
    rules: { 'no-restricted-syntax': ['error', ...TEXT_SIZE_SELECTORS] },
  }).length
}

// Joined at run time: the rule would report a literal of this file holding a size.
const sized = (size: string) => ['text-', '[', size, ']'].join('')
const literal = (value: string) => `const a = ${JSON.stringify(value)}`
const template = (value: string) => 'const a = `' + value + ' ${b}`'

test('reports a pixel size class', () => {
  const bad = [sized('13px'), 'flex ' + sized('11.5px'), '@3xl:' + sized('12px'), sized('9px') + '!']
  for (const value of bad) {
    expect(lint(literal(value)), value).toBe(1)
    expect(lint(template(value)), value).toBe(1)
  }
})

test('passes tokens and other text classes', () => {
  for (const value of ['text-meta text-12h', sized('var(--t)'), sized('0.92em')]) {
    expect(lint(literal(value)), value).toBe(0)
    expect(lint(template(value)), value).toBe(0)
  }
})
