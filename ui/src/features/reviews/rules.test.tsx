import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../../sdk/testing'
import { AddRule, RuleLine, Rules, pickShown, ruleBrief, ruleCall, ruleWho } from './rules'

import type { RuleRow } from '../../sdk'

const hold = vi.hoisted((): { rules: RuleRow[] } => ({ rules: [] }))

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const b = () =>
    testBoard({
      rules: hold.rules,
      repos: ['patrol', 'core', 'api', ...Array.from({ length: 11 }, (_, i) => `svc${String(i + 1).padStart(2, '0')}`)],
      developers: ['anna', 'bob', 'cara', ...Array.from({ length: 9 }, (_, i) => `dev${i + 1}`)],
    })
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const runMock = vi.hoisted(() => vi.fn((..._: unknown[]) => Promise.resolve(true)))
vi.mock('../../lib/api', async orig => ({ ...(await orig<typeof import('../../lib/api')>()), run: runMock }))

const now = Math.floor(Date.now() / 1000)
const rule = (over: Partial<RuleRow>): RuleRow => ({
  id: 1,
  authors: [],
  repos: [],
  level: 'review',
  created: now - 2 * 86400,
  matched: 0,
  ...over,
})

beforeEach(() => {
  localStorage.clear()
  runMock.mockClear()
  hold.rules = []
})

describe('ruleWho', () => {
  it('names authors, repos or both, plural for several', () => {
    expect(ruleWho({ authors: [], repos: ['core'] })).toBe('repo core')
    expect(ruleWho({ authors: ['anna'], repos: [] })).toBe('author anna')
    expect(ruleWho({ authors: ['anna'], repos: ['core'] })).toBe('author anna + repo core')
    expect(ruleWho({ authors: ['anna', 'bob'], repos: ['core', 'api'] })).toBe('authors anna, bob + repos core, api')
  })
})

describe('ruleBrief', () => {
  it('keeps up to 3 names and squeezes longer lists into a count', () => {
    expect(ruleBrief({ authors: ['anna', 'bob', 'cara'], repos: ['core'] })).toBe('authors anna, bob, cara + repo core')
    expect(ruleBrief({ authors: ['a', 'b', 'c', 'd'], repos: [] })).toBe('4 authors')
    expect(ruleBrief({ authors: [], repos: ['a', 'b', 'c', 'd', 'e'] })).toBe('5 repos')
    expect(ruleBrief({ authors: ['a', 'b', 'c', 'd'], repos: ['core'] })).toBe('4 authors + repo core')
  })
})

describe('ruleCall', () => {
  it('joins lists by commas and sends - for none', () => {
    expect(ruleCall(undefined, 'comment', ['anna', 'bob'], [])).toEqual({
      cmd: 'rule-add',
      args: { level: 'comment', authors: 'anna,bob', repos: '-' },
    })
    expect(ruleCall(undefined, 'review', [], ['core', 'api']).args).toEqual({
      level: 'review',
      authors: '-',
      repos: 'core,api',
    })
    expect(ruleCall(undefined, 'approve', [], []).args).toBeUndefined()
    const three = rule({ id: 3 })
    expect(ruleCall(three, 'comment', ['anna'], [])).toEqual({
      cmd: 'rule-edit',
      args: { id: 3, level: 'comment', authors: 'anna', repos: '-' },
    })
    expect(ruleCall(three, 'review', [], []).args).toBeUndefined()
  })
})

describe('RuleLine', () => {
  it('shows who it takes, the level as a tag, what it does and the matched count', () => {
    const { container } = render(<RuleLine r={rule({ authors: ['anna'], level: 'approve', matched: 1 })} />)
    expect(container.textContent).toContain('author anna')
    expect(container.textContent).toContain('approve')
    expect(container.textContent).toContain('also sets ✓ when no blocker, should or question stands')
    expect(container.textContent).toContain('1 matched')
  })

  it('shows a long list in brief and the full list in the title', () => {
    const authors = ['a1', 'a2', 'a3', 'a4', 'a5']
    const { container } = render(<RuleLine r={rule({ authors })} />)
    expect(container.textContent).toContain('5 authors')
    expect(container.textContent).not.toContain('a1')
    expect(container.querySelector('[title]')?.getAttribute('title')).toBe(ruleWho({ authors, repos: [] }))
  })

  it('tones review idle and comment or approve claude', () => {
    const tone = (level: string) =>
      render(<RuleLine r={rule({ repos: ['core'], level })} />).container.querySelector('.t-idle, .t-claude')?.className
    expect(tone('review')).toContain('t-idle')
    expect(tone('comment')).toContain('t-claude')
    expect(tone('approve')).toContain('t-claude')
  })

  it('leaves out a zero matched count', () => {
    const { container } = render(<RuleLine r={rule({ repos: ['core'] })} />)
    expect(container.textContent).not.toContain('matched')
  })

  it('names the overriding rule only when there is one', () => {
    const over = render(<RuleLine r={rule({ repos: ['core'], overridden_by: 3 })} />)
    expect(over.container.textContent).toContain('overridden by #3, never applies')
    cleanup()
    const plain = render(<RuleLine r={rule({ repos: ['core'] })} />)
    expect(plain.container.textContent).not.toContain('overridden')
  })
})

describe('Rules', () => {
  it('lists a row per rule with the add line and the precedence note', () => {
    hold.rules = [
      rule({ id: 1, repos: ['core'] }),
      rule({ id: 2, authors: ['anna'], repos: ['core'], level: 'comment' }),
    ]
    const { container } = render(<Rules />)
    expect(container.querySelectorAll('[id^="rule-"]')).toHaveLength(2)
    expect(container.textContent).toContain('The most specific rule wins')
    expect(screen.getByTitle('Authors')).toBeTruthy()
  })

  it('gives each rule a delete menu', () => {
    hold.rules = [rule({ id: 1, repos: ['core'] }), rule({ id: 2, authors: ['anna'], level: 'comment', matched: 3 })]
    const { container } = render(<Rules />)
    expect(container.querySelectorAll('[id^="rule-"] button[aria-label="More"]')).toHaveLength(2)
    expect(container.querySelector('#rule-2')?.textContent).toContain('3 matched')
  })

  it('shows the add line with no rules', () => {
    const { container } = render(<Rules />)
    expect(container.textContent).toContain('takes no MR')
    expect(screen.getByTitle('Repos')).toBeTruthy()
  })
})

const open = (title: string) => fireEvent.pointerDown(screen.getByTitle(title), { button: 0, ctrlKey: false })
const names = () => screen.getAllByRole('option').map(e => e.textContent)
const search = (value: string) => fireEvent.change(screen.getByRole('combobox'), { target: { value } })
const close = async () => {
  fireEvent.keyDown(screen.getByRole('combobox'), { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('menu')).toBeNull())
}

describe('pickShown', () => {
  const twelve = Array.from({ length: 12 }, (_, i) => `a${i + 1}`)

  it('shows the first 3 with an empty query', () => {
    expect(pickShown(twelve, [], '')).toEqual({ shown: ['a1', 'a2', 'a3'], more: 9 })
  })

  it('caps a query at 10', () => {
    const r = pickShown(twelve, [], 'A')
    expect(r.shown).toHaveLength(10)
    expect(r.more).toBe(2)
  })

  it('filters case-insensitively and keeps picks first, outside the limit', () => {
    expect(pickShown(['api', 'core', 'cobalt'], ['api'], 'CO')).toEqual({ shown: ['api', 'core', 'cobalt'], more: 0 })
    expect(pickShown(['api', 'core', 'cobalt'], ['api'], 'CORE')).toEqual({ shown: ['api', 'core'], more: 0 })
  })
})

describe('AddRule', () => {
  it('opens Authors with search and 3 options, and Repos without patrol', async () => {
    render(<AddRule />)
    expect(screen.queryByRole('combobox')).toBeNull()
    expect(screen.getByTitle('Authors').textContent).toContain('Any')

    open('Authors')
    await screen.findAllByRole('option')
    expect(screen.getByPlaceholderText('Search authors…')).toBeTruthy()
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('combobox')))
    expect(names()).toEqual(['anna', 'bob', 'cara'])
    expect(screen.getByText('+9 more, type to narrow')).toBeTruthy()
    cleanup()

    render(<AddRule />)
    open('Repos')
    await screen.findAllByRole('option')
    expect(screen.getByPlaceholderText('Search repos…')).toBeTruthy()
    expect(names()).toEqual(['core', 'api', 'svc01'])
    expect(screen.getByText('+10 more, type to narrow')).toBeTruthy()

    search('svc')
    expect(names()).toHaveLength(10)
    expect(screen.getByText('+1 more, type to narrow')).toBeTruthy()
    search('patrol')
    expect(screen.queryAllByRole('option')).toHaveLength(0)
  })

  it('shows No match for a query that matches nothing', async () => {
    render(<AddRule />)
    open('Authors')
    await screen.findAllByRole('option')
    search('zzz')
    expect(screen.getByText('No match')).toBeTruthy()
    expect(screen.queryAllByRole('option')).toHaveLength(0)
  })

  it('keeps the panel and query while ticking, and shows picks that no longer match', async () => {
    render(<AddRule />)
    open('Authors')
    await screen.findAllByRole('option')
    search('a')
    fireEvent.click(screen.getByRole('option', { name: 'anna' }))
    fireEvent.click(screen.getByRole('option', { name: 'cara' }))
    expect(screen.getByRole<HTMLInputElement>('combobox').value).toBe('a')
    expect(screen.getByRole('option', { name: 'anna' }).getAttribute('data-checked')).toBe('true')

    search('bob')
    expect(names()).toEqual(['anna', 'cara', 'bob'])
    fireEvent.click(screen.getByRole('option', { name: 'anna' }))
    search('anna')
    expect(screen.getByRole('option', { name: 'anna' }).getAttribute('data-checked')).toBe('false')
    fireEvent.click(screen.getByRole('option', { name: 'anna' }))
    await close()
    expect(screen.getByTitle('Authors').textContent).toContain('cara, anna')
  })

  it('sends rule-add with the picked authors and repos', async () => {
    render(<AddRule />)
    open('Authors')
    await screen.findAllByRole('option')
    search('an')
    fireEvent.click(screen.getByRole('option', { name: 'anna' }))
    search('bo')
    fireEvent.click(screen.getByRole('option', { name: 'bob' }))
    expect(screen.getByRole('option', { name: 'anna' }).getAttribute('data-checked')).toBe('true')
    await close()
    expect(screen.getByTitle('Authors').textContent).toContain('anna, bob')

    open('Repos')
    fireEvent.click(await screen.findByRole('option', { name: 'core' }))
    await close()

    fireEvent.click(screen.getByText('Add rule'))
    await waitFor(() => expect(runMock).toHaveBeenCalled())
    expect(runMock.mock.calls[0].slice(0, 2)).toEqual([
      'rule-add',
      { level: 'review', authors: 'anna,bob', repos: 'core' },
    ])
  })

  it('edits a rule from its menu: the form starts from the rule and saves through rule-edit', async () => {
    render(<RuleLine r={rule({ id: 1, authors: ['anna'], repos: ['core'], level: 'comment' })} />)
    fireEvent.pointerDown(screen.getByLabelText('More'), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByText('Edit rule'))
    expect(screen.getByTitle('Authors').textContent).toContain('anna')
    expect(screen.getByTitle('Repos').textContent).toContain('core')
    expect(screen.getByTitle('Level').textContent).toContain('comment')
    fireEvent.click(screen.getByText('Save rule'))
    await waitFor(() => expect(runMock).toHaveBeenCalled())
    expect(runMock.mock.calls[0].slice(0, 2)).toEqual([
      'rule-edit',
      { id: 1, level: 'comment', authors: 'anna', repos: 'core' },
    ])
  })

  it('closes the edit form on Cancel and sends nothing', async () => {
    render(<RuleLine r={rule({ id: 1, authors: ['anna'], level: 'comment' })} />)
    fireEvent.pointerDown(screen.getByLabelText('More'), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByText('Edit rule'))
    fireEvent.click(screen.getByText('Cancel'))
    expect(screen.queryByText('Save rule')).toBeNull()
    expect(runMock).not.toHaveBeenCalled()
  })

  it('stays inert with no author and no repo', () => {
    render(<AddRule />)
    fireEvent.click(screen.getByText('Add rule'))
    expect(runMock).not.toHaveBeenCalled()
  })
})
