import { cleanup, fireEvent, render } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { AskQuestion } from './ask-question'

afterEach(cleanup)

const withDefaults = (action: string, names: string[], was = '1h', question = 'Why?') => {
  const moved = { feature: 'issues', was, value: '2h', builtin: '2h', store: 'config.yml', set: false }
  const gate_replay = { tree: 't', judged: 1, skipped: 0, defaults: names.map(key => ({ ...moved, key })) }
  const ask = { question, options: [{ key: 'Go', label: 'Go', action }] }
  const { container, getByRole } = render(<AskQuestion ask={ask} extra={{ gate_replay }} />)
  return { text: () => container.textContent ?? '', getByRole }
}

describe('the defaults of a land ask', () => {
  it.each([
    ['a land ask', 'land', true],
    ['another ask', 'reply', false],
  ])('are drawn under %s only', (_, action, drawn) => {
    expect(withDefaults(action, ['stuck_after']).text().includes('stuck_after')).toBe(drawn)
  })

  it('fold past ten rows', () => {
    const names = Array.from({ length: 12 }, (_, k) => `key_${k + 10}`)
    const { text, getByRole } = withDefaults('land', names)
    expect([text().includes('key_19'), text().includes('key_20')]).toEqual([true, false])
    fireEvent.click(getByRole('button', { name: 'Show more 2' }))
    expect(text().includes('key_21')).toBe(true)
  })

  it('leave the question, an empty previous value read as in it', () => {
    const question =
      'Reasons:\n- Defaults:\n  - `issues.stuck_after: empty → 2h`\n  - the values were not compared: x\n\nDecide.'
    const { text } = withDefaults('land', ['stuck_after'], '', question)
    expect(text()).toMatch(/Defaults:.*empty → .*Decide\./s)
    expect(text().match(/stuck_after/g)).toHaveLength(1)
    expect(text()).toContain('values were not compared')
    expect(text()).toContain('empty → ')
    expect(text()).not.toContain('unset')
  })
})
