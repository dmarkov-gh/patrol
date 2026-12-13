import { cleanup, fireEvent, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { item, kitMocks, openKit } from './pages-test-kit'

kitMocks()

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})

describe('Leader forms', () => {
  // The block a kit State draws, found by its caption.
  const stateOf = (c: HTMLElement | null, name: string) => {
    const caption = [...(c?.querySelectorAll('span') ?? [])].find(s => s.textContent === name)
    expect(caption, name).toBeDefined()
    return within(caption?.parentElement ?? document.body)
  }
  // A button's name, with or without the hint an inert one adds in parentheses.
  const named = (label: string) => new RegExp('^' + label + '(\\(|$)')
  // One item of the page, drawn alone.
  const kit = (slug: string, name: string) => {
    cleanup()
    return item(openKit(slug, new URLSearchParams({ item: name }).toString()), name)
  }

  it('draws the issue comment form at every ask', () => {
    const card = kit('leaders-issues', 'IssueCard')
    const asks: [string, string[]][] = [
      ['triage ask · Answer', ['Answer', 'Drop']],
      ['groom ask · Go', ['Go', 'Rework', 'Drop']],
      ['mockup ask · Approve', ['Approve', 'Rework', 'Drop']],
      ['mockup-only ask · Approve and close', ['Approve', 'Rework', 'Drop']],
      ['cap ask · Continue, Skip to Land and Send', ['Continue', 'Skip to Land', 'Send']],
      ['wontfix ask · Close and Plan', ['Close', 'Plan']],
      ['land ask · Land', ['Land', 'Rework', 'Drop']],
    ]
    for (const [name, buttons] of asks) {
      const s = stateOf(card, name)
      for (const b of buttons)
        expect(s.getAllByRole('button', { name: named(b) }).length, name + ' · ' + b).toBeGreaterThan(0)
    }
    expect(stateOf(card, 'triage ask · Answer').queryByRole('button', { name: named('Send') })).toBeNull()
    expect(
      stateOf(card, 'mockup-only ask · Approve and close').getByRole('button', {
        name: named('Approve'),
        description: /close the issue/,
      }),
    ).not.toBeNull()
    const sketch = stateOf(card, 'mockup ask · designer’s chat open: the answers inert')
    for (const b of ['Approve', 'Rework'])
      expect(sketch.getByRole('button', { name: named(b) }).getAttribute('aria-disabled'), b).toBe('true')
    const approve = stateOf(card, 'mockup ask · Approve').getByRole('button', { name: named('Approve') })
    expect(approve.getAttribute('aria-disabled')).toBeNull()
    expect(stateOf(card, 'land ask · Land').queryByRole('switch')).toBeNull()
    for (const [name, on] of [
      ['land ask · reload off', 'false'],
      ['land ask · reload on', 'true'],
      ['land ask · reload required', 'true'],
    ]) {
      const s = stateOf(card, name)
      expect(s.getAllByRole('button', { name: named('Land') }).length).toBeGreaterThan(0)
      expect(s.getByRole('switch', { name: 'reload' }).getAttribute('aria-checked')).toBe(on)
    }
    expect(
      stateOf(card, 'land ask · reload required').getByRole('switch', { name: 'reload' }).getAttribute('aria-disabled'),
    ).toBe('true')
    expect(stateOf(card, '#401 done').getAllByRole('button', { name: named('Follow up') }).length).toBeGreaterThan(0)
  })

  it('keeps each form state’s draft to itself', () => {
    const box = (c: HTMLElement | null, name: string, label: RegExp) =>
      stateOf(c, name).getByLabelText<HTMLTextAreaElement>(label, { selector: 'textarea' })
    const states: [string, string, RegExp, string[]][] = [
      ['leaders-issues', 'IssueCard', /^Write to/, ['triage ask · Answer', 'groom ask · Go', 'land ask · reload on']],
      [
        'task-parts',
        'PartCard',
        /^What to change$/,
        ['ask: Rework and Drop under What to change', 'ask: amended by the pending design, Ship held'],
      ],
    ]
    for (const [slug, block, label, [typed, ...others]] of states) {
      fireEvent.change(box(kit(slug, block), typed, label), { target: { value: 'only here' } })
      const again = kit(slug, block)
      expect(box(again, typed, label).value, typed).toBe('only here')
      for (const name of others) expect(box(again, name, label).value, name).toBe('')
    }
  })

  it('draws the review pick, design and part forms', () => {
    const review = kit('leaders-reviews', 'ReviewPage')
    const again = stateOf(review, 'no chat; the pick: What to look at again, Review again and Post nothing')
    expect(again.getByRole('textbox', { name: 'What to look at again' })).not.toBeNull()
    expect(again.getAllByRole('button', { name: named('Review again') }).length).toBeGreaterThan(0)
    expect(again.getAllByRole('button', { name: named('Post nothing') }).length).toBeGreaterThan(0)
    const alone = stateOf(review, 'the pick without Again: Post nothing alone')
    expect(alone.queryByRole('textbox', { name: 'What to look at again' })).toBeNull()
    expect(alone.getAllByRole('button', { name: named('Post nothing') }).length).toBeGreaterThan(0)

    const design = kit('leaders-foreman', 'DesignBox')
    expect(stateOf(design, 'pending').queryByRole('textbox')).toBeNull()
    expect(stateOf(design, 'Request changes open').getByRole('textbox', { name: 'Request changes' })).not.toBeNull()
    expect(
      stateOf(design, 'locked by the research chat')
        .getByRole('button', { name: named('Request changes') })
        .getAttribute('aria-disabled'),
    ).toBe('true')

    const part = kit('task-parts', 'PartCard')
    expect(
      stateOf(part, 'ask: Rework and Drop under What to change').getByRole('textbox', { name: 'What to change' }),
    ).not.toBeNull()
    expect(
      stateOf(part, 'ask: the Ship form with findings').getByRole('textbox', { name: 'Comment to the coder' }),
    ).not.toBeNull()
    const held = stateOf(part, 'ask: amended by the pending design, Ship held')
    expect(held.queryByRole('button', { name: named('Ship') })).toBeNull()
    expect(held.getByRole('textbox', { name: 'What to change' })).not.toBeNull()
    expect(stateOf(part, 'no ask: Resume').getAllByRole('button', { name: named('Resume') }).length).toBeGreaterThan(0)
  })
})
