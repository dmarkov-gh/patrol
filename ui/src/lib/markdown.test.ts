import { describe, expect, it } from 'vitest'

import { plainLine } from './markdown'

describe('plainLine', () => {
  it.each([
    ['## **Ship** the `retry` fix?', 'Ship the retry fix?'],
    ['> - [the MR](https://x.test/a_b_(c)) is __ready__, ~~not~~ *now*', 'the MR is ready, not now'],
    ['**`x`** and ***both*** and **a _b_ c**.', 'x and both and a b c.'],
    ['1. **Какой** репозиторий?', 'Какой репозиторий?'],
    ['#337 keeps snake_case and 2 * 3 * 4', '#337 keeps snake_case and 2 * 3 * 4'],
    ['globs ui/**/*.ts and app/**/*.go', 'globs ui/**/*.ts and app/**/*.go'],
    ['**/*.ts or *.go', '**/*.ts or *.go'],
    ['run `a **b** _c_` now', 'run a **b** _c_ now'],
    ['an unpaired ** and ` stay', 'an unpaired ** and ` stay'],
    ['\n---\n##\n**Which repo?**\nmore', 'Which repo?'],
    ['```sh\nmake **all**\n```', 'make **all**'],
    ['```\n```\nafter', 'after'],
    ['', ''],
    ['---\n> ', ''],
  ])('%j', (text, want) => {
    expect(plainLine(text)).toBe(want)
  })
})
