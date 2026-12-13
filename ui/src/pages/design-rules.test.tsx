import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import design from '../../../docs/ui/design.md?raw'
import ux from '../../../docs/ui/ux.md?raw'
import { DesignRules } from './design-rules'

afterEach(cleanup)

const bullets = design.split('\n').filter(l => l.startsWith('- '))
const idOf = (line: string) => /^- `([a-z][a-z0-9-]*)`: /.exec(line)?.[1]
const ids = bullets.map(idOf)

describe('DesignRules', () => {
  it('has an id of its own on every design.md bullet', () => {
    expect(bullets.filter(l => !idOf(l))).toEqual([])
    const all = [...ids, ...ux.split('\n').map(idOf)].filter(Boolean)
    expect(all.filter((id, i) => all.indexOf(id) !== i)).toEqual([])
  })

  it('lists every rule with its count, links the last finding and opens the text', () => {
    const [cited = '', uncited] = ids
    const { container } = render(<DesignRules cites={[{ rule: cited, cites: 3, last: 100, seq: 12, item: 118 }]} />)
    for (let more = screen.queryByText(/^Show more/); more; more = screen.queryByText(/^Show more/)) {
      fireEvent.click(more)
    }
    const rows = [...container.querySelectorAll<HTMLElement>('[data-rule]')]
    expect(rows.map(r => r.dataset.rule)).toEqual(ids)

    const [first, second] = rows
    expect(first.querySelector('[title="cited 3 times in 30 days"]')?.textContent).toBe('3')
    expect([...first.querySelectorAll('a')].map(a => a.getAttribute('href'))).toEqual([
      '#/patrol/record/item/118',
      '#/patrol/record/event/12',
    ])
    expect(second.dataset.rule).toBe(uncited)
    expect(second.querySelector('[title="cited 0 times in 30 days"]')?.textContent).toBe('0')
    expect(second.querySelector('a')).toBeNull()

    expect(second.querySelector('.md')).toBeNull()
    fireEvent.click(within(second).getByRole('button'))
    expect(second.querySelector('.md')).not.toBeNull()
  })
})
