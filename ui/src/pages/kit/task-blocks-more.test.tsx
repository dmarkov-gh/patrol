import type { ReactNode } from 'react'

import { cleanup, render } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { Kit } from '../../features/page'
import { LONG_TEXT } from './fixtures'
import { testBoard } from '../../fixtures/test-board'
import { BoardFixture } from '../../lib/store'
import { TaskLists, TaskListsWide } from '../../features/tasks'
import { item, kitMocks } from './pages-test-kit'

kitMocks()

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})

describe('Task blocks', () => {
  const at = (slug: string, fixture: string, name: string) => {
    const hash = '#/ui-kit/components/' + slug
    history.replaceState(null, '', '/?' + new URLSearchParams({ fixture, item: name }).toString() + hash)
    return hash
  }
  const draw = (slug: string, fixture: string, name: string) => {
    cleanup()
    at(slug, fixture, name)
    return render(<Kit section="components" slug={slug} />).container
  }

  it('draws the task hero at every stage', () => {
    const hero = item(draw('task-scene', 'default', 'PlannerHero'), 'PlannerHero')
    const current = (name: string) => {
      const state = [...(hero?.querySelectorAll('span') ?? [])].find(s => s.textContent === name)?.parentElement
      const words = [...(state?.querySelectorAll('[data-track] .ml-1') ?? [])]
      return words.map(s => s.textContent?.replace(/ \d+\/\d+$/, ''))
    }
    for (const stage of ['research', 'design', 'parts', 'release', 'done'])
      expect(current('stage ' + stage)).toEqual([stage])
  })

  it('draws TaskPage and Files from TaskFixture, Skeleton while loading', () => {
    const shown = (fixture: string, name: string) => item(draw('task-scene', fixture, name), name)
    const page = shown('default', 'TaskPage')
    expect(page?.textContent).toContain('Retry the poster within a budget')
    expect(page?.querySelector('#t-parts')).toBeNull()
    expect(page?.querySelector('a[href*="/part/"]')?.textContent).toBe('pictures')
    expect(page?.querySelector('a[href$="/parts"]')).not.toBeNull()
    const files = shown('default', 'Files · FileBody')
    expect(files?.textContent).toContain('a slow lesson doubles every poster')
    expect(files?.querySelector('nav + .card svg.animate-spin')).toBeNull()
    expect(shown('loading', 'TaskPage')?.querySelector('.shimmer')).not.toBeNull()
    expect(shown('loading', 'Files · FileBody')?.querySelector('.shimmer')).not.toBeNull()
    const fails = [...(shown('failing', 'TaskPage')?.querySelectorAll('.text-fail') ?? [])].map(e => e.textContent)
    expect(fails.some(s => s?.includes('502 Bad Gateway'))).toBe(true)
  })

  it('draws task/activity’s Activity on Task activity', () => {
    const activity = item(draw('task-scene', 'default', 'Task activity'), 'Task activity')
    const own = activity?.querySelector('#t-activity')
    expect(own).not.toBeNull()
    expect(own?.querySelector('[aria-label="Write to planner"]')).not.toBeNull()
    expect(own?.textContent).toContain('git push origin')
  })

  it('draws the wide diff from the fixture and the part card’s diff', () => {
    const parts = item(draw('task-parts', 'default', 'PartCard'), 'PartCard')
    expect(parts?.querySelector('#part-diff')?.textContent).toContain('gate/args.go')
    const diffs = item(draw('task-scene', 'default', 'DiffCard'), 'DiffCard')
    expect(diffs?.textContent).toContain('No worktrees to diff.')
    expect(diffs?.textContent).toContain('exit 128')
    expect(diffs?.textContent).toContain('Whole branch')
  })

  it('shapes the part and list blocks by the fixture', () => {
    const text = (slug: string, fixture: string, name: string) => item(draw(slug, fixture, name), name)?.textContent
    expect(text('task-parts', 'waiting', 'PartAsks')).toContain('asks you')
    expect(text('task-parts', 'empty', 'PartsSection')).toContain('No parts yet')
    expect(text('task-lists', 'empty', 'TaskLists · TaskListsWide')).toContain('No task in work.')
    expect(text('task-lists', 'long', 'TaskCard')).toContain(LONG_TEXT)
    expect(text('task-lists', 'failing', 'ChatsSection · ChatsWide')).toContain('focus failed')
  })

  it('draws TaskLists and TaskListsWide on a board without research, the reports empty', () => {
    const board = testBoard()
    Reflect.deleteProperty(board, 'research')
    const wrap = (lists: ReactNode) => render(<BoardFixture.Provider value={board}>{lists}</BoardFixture.Provider>)
    expect(wrap(<TaskLists q="" setQ={() => {}} />).container.textContent).toContain('In progress')
    cleanup()
    expect(wrap(<TaskListsWide q="" />).container.textContent).toContain('In progress')
  })
})
