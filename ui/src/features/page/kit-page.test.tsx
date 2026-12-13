import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { COLOURS, CONTROLS, MOTION, ROWS, at, hero, names, registerKitPageHooks, testBoard } from '../../sdk/testing'
import {
  GROUPS,
  KEYFRAMES,
  KIT_ROUTE,
  ROW_ITEMS,
  SECTIONS,
  SPLIT_PAGES,
  TONES,
  groupOf,
  groupRoute,
  kitRoute,
} from './catalog'
import { Kit } from './kit'

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})
vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  let b: ReturnType<typeof testBoard> | undefined
  const board = () => (b ??= testBoard({ areas: [] }))
  return {
    ...real,
    useBoard: board,
    useLoadedBoard: board,
    useBoardKey: <T,>(f: (b: ReturnType<typeof board>) => T) => f(board()),
    useSteward: () => board().steward,
  }
})

registerKitPageHooks()

describe('Kit page', () => {
  const toolbar = (c: HTMLElement) => {
    const bar = c.querySelector<HTMLElement>('[data-kit-toolbar]')
    if (!bar) throw new Error('no control panel')
    return bar
  }

  it('has its title, a link to the designer and the control panel', () => {
    const { container } = render(<Kit {...ROWS} />)
    const h1 = screen.getByRole('heading', { level: 1 })
    expect(h1.textContent).toBe('UI kit')
    expect(h1.querySelector('a')?.getAttribute('href')).toBe('#/' + KIT_ROUTE.join('/'))
    expect(screen.getByRole('link', { name: 'Designer' }).getAttribute('href')).toBe('#/patrol/critters/designer')
    expect(container.querySelector('header')?.textContent).toContain('Components › Rows')
    const bar = within(toolbar(container))
    expect(bar.getByRole('radiogroup', { name: 'Theme' })).toBeTruthy()
    expect(bar.getByRole('switch', { name: /^Motion/ })).toBeTruthy()
    expect(bar.getByRole('switch', { name: /^Compare/ })).toBeTruthy()
    for (const name of ['Fixture', 'Mode']) expect(toolbar(container).textContent).toContain(name + ':')
  })

  it('draws the tree with Hero, Controls, Blocks, Leader, Task and Patrol blocks nested', () => {
    const { container } = render(<Kit {...ROWS} />)
    const tree = screen.getByRole('navigation', { name: 'UI kit' })
    expect(toolbar(container).contains(tree)).toBe(false)
    for (const [, title] of SECTIONS) expect(tree.textContent).toContain(title)
    const links = [...tree.querySelectorAll('a')]
    expect(links.map(a => a.getAttribute('href'))).toEqual(GROUPS.map(g => '#/' + groupRoute(g).join('/')))
    expect(tree.querySelector('a[aria-current="page"]')?.textContent).toMatch(/^Rows/)
    for (const parent of ['Hero', 'Controls', 'Blocks', 'Leader blocks', 'Task blocks', 'Patrol blocks'])
      expect(within(tree).getAllByText(parent), parent).toHaveLength(1)
    for (const s of SPLIT_PAGES) {
      const head = within(tree).getByText(s.title)
      for (const p of s.pages) {
        const a = tree.querySelector(`a[href="#/${KIT_ROUTE.join('/')}/components/${p.id}"]`)
        if (!a) throw new Error('no link for ' + p.id)
        expect(a.parentElement?.classList.contains('ml-4')).toBe(true)
        expect(head.compareDocumentPosition(a) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
      }
    }
  })

  it('resolves the old controls, blocks and patrol slugs to their subpage', () => {
    const slug = (g: { slug: string }) => g.slug
    expect(slug(groupOf('components', 'controls'))).toBe('controls-actions')
    expect(slug(groupOf('components', 'blocks'))).toBe('blocks-containers')
    expect(slug(groupOf('components', 'patrol'))).toBe('patrol-widgets')
    expect(slug(groupOf('controls'))).toBe('controls-actions')
    expect(slug(groupOf('components', 'controls', 'Composer'))).toBe('controls-hints')
    expect(slug(groupOf('components', 'controls', 'nope'))).toBe('controls-actions')
    expect(slug(groupOf('components', 'controls-hints'))).toBe('controls-hints')
  })

  it('resolves the old leaders slug to its subpage', () => {
    const slug = (g: { slug: string }) => g.slug
    expect(slug(groupOf('components', 'leaders'))).toBe('leaders-shared')
    expect(slug(groupOf('components', 'leaders', 'AskRow'))).toBe('leaders-shared')
    expect(slug(groupOf('components', 'leaders', 'IssueCard'))).toBe('leaders-issues')
    expect(slug(groupOf('components', 'leaders', 'RolloutAsk'))).toBe('leaders-foreman')
    expect(slug(groupOf('components', 'leaders', 'Rule form'))).toBe('leaders-reviews')
    expect(kitRoute('components', 'leaders', 'Findings')).toEqual([...KIT_ROUTE, 'components', 'leaders-reviews'])
    expect(kitRoute('components', 'leaders')).toEqual([...KIT_ROUTE, 'components', 'leaders-shared'])
  })

  it('draws the leaders subpage holding the item for the old slug and ?item=', () => {
    at('?item=Rule form')
    const { container } = render(<Kit section="components" slug="leaders" />)
    expect(names(container)).toEqual(['Rule form'])
  })

  it('draws the subpage holding the item for Kit with an old slug and ?item=', () => {
    at('?item=Composer')
    const { container } = render(<Kit section="components" slug="controls" />)
    expect(names(container)).toEqual(['Composer'])
  })

  it('mounts a demo only when it nears the viewport', () => {
    type Hit = (entries: { isIntersecting: boolean }[]) => void
    const watched: { cb: Hit; el: Element }[] = []
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        cb: Hit
        constructor(cb: Hit) {
          this.cb = cb
        }
        observe(el: Element) {
          watched.push({ cb: this.cb, el })
        }
        disconnect() {}
      },
    )
    try {
      const first = render(<Kit {...ROWS} />)
      const item = first.container.querySelector<HTMLElement>('[data-kit-item="TaskLine"]')
      expect(item?.id).toBe('kit-rows-taskline')
      expect(item?.querySelector('[data-kit-dry]')).toBeNull()
      expect(item?.textContent).toContain('TaskLine')
      const mine = watched.find(w => item?.contains(w.el))
      if (!mine) throw new Error('not watched')
      act(() => mine.cb([{ isIntersecting: true }]))
      expect(item?.querySelector('[data-kit-dry]')).not.toBeNull()
      first.unmount()
      at('?item=TaskLine')
      const picked = render(<Kit {...ROWS} />)
      expect(picked.container.querySelector('[data-kit-item="TaskLine"] [data-kit-dry]')).not.toBeNull()
      picked.unmount()
      at('', '#/ui-kit/components/rows#kit-rows-taskline')
      const anchored = render(<Kit {...ROWS} />)
      expect(anchored.container.querySelector('[data-kit-item="TaskLine"] [data-kit-dry]')).not.toBeNull()
    } finally {
      vi.stubGlobal('IntersectionObserver', undefined)
    }
  })

  it('lists the open group’s items in the tree and picks one on a click', () => {
    render(<Kit {...ROWS} />)
    const tree = screen.getByRole('navigation', { name: 'UI kit' })
    const picks = [...tree.querySelectorAll('button')]
    expect(picks.map(b => b.textContent)).toEqual(ROW_ITEMS.map(i => i.name))
    fireEvent.click(within(tree).getByRole('button', { name: 'MRLine' }))
    expect(location.search).toBe('?item=MRLine')
  })

  it('opens on its front page: a card per group in each section, every filter inert', () => {
    const { container } = render(<Kit />)
    expect(container.querySelector('[data-kit-column]')).toBeNull()
    const heads = [...container.querySelectorAll('h2')].map(h => h.textContent)
    expect(heads).toEqual(SECTIONS.map(([, title]) => title))
    const cards = [...container.querySelectorAll('.card')]
    expect(cards.map(a => a.getAttribute('href'))).toEqual(GROUPS.map(g => '#/' + groupRoute(g).join('/')))
    const bar = within(toolbar(container))
    expect(bar.getByRole('switch', { name: /^Motion/ }).hasAttribute('disabled')).toBe(true)
    expect(bar.getByRole('switch', { name: /^Compare/ }).hasAttribute('disabled')).toBe(true)
  })

  it('shows the colours of the theme picked', () => {
    const dark = render(<Kit {...COLOURS} />)
    expect(dark.container.querySelector('[data-kit-item="--bg"]')?.textContent).toContain('#0c0c10')
    expect(dark.container.querySelectorAll('[data-kit-theme="dark"]').length).toBe(TONES.length)
    expect(dark.container.querySelectorAll('[data-kit-theme="light"]').length).toBe(0)
    dark.unmount()
    at('?theme=light')
    const light = render(<Kit {...COLOURS} />)
    expect(light.container.querySelector('[data-kit-item="--bg"]')?.textContent).toContain('#f6f6f8')
  })

  it('shows a Cmd at rest, armed, busy and inert', () => {
    const { container } = render(<Kit {...CONTROLS} />)
    const cmd = container.querySelector('[data-kit-item="Cmd"]')
    const buttons = [...(cmd?.querySelectorAll('button') ?? [])]
    expect(buttons.slice(0, 4).map(b => b.getAttribute('aria-label') ?? b.textContent)).toEqual([
      'Stop',
      'Confirm: End its sessions now?',
      'Stop',
      'Stop (patrol stopping)',
    ])
    expect(buttons[2].querySelector('svg.animate-spin')).not.toBeNull()
  })

  it('shows the Switch on, off and inert', () => {
    const { container } = render(<Kit {...CONTROLS} />)
    const sw = [...(container.querySelector('[data-kit-item="Switch"]')?.querySelectorAll('[role="switch"]') ?? [])]
    expect(sw.map(s => s.getAttribute('aria-checked'))).toEqual(['true', 'false', 'true'])
    expect(sw.map(s => s.hasAttribute('disabled'))).toEqual([false, false, true])
    fireEvent.click(sw[0])
    expect(sw[0].getAttribute('aria-checked')).toBe('false')
  })

  it('shows no intake toggle, terminal button, ask or crew in a steward act', () => {
    const { container } = render(<Kit {...hero('acts')} />)
    const acts = container.querySelector('[data-kit-item="Steward acts"]')
    expect(acts?.querySelector('[aria-label^="Takes new issues"], [aria-label^="Intake paused"]')).toBeNull()
    expect(acts?.querySelector('[aria-label="Open the steward\'s terminal"]')).toBeNull()
  })

  it('shapes the rows by the fixture', () => {
    at('?fixture=failing')
    const { container } = render(<Kit {...ROWS} />)
    expect(container.textContent).toContain('CI failed')
  })

  it('shows the unit rows, auto lit, unlit and inert, and the wide devkube row', () => {
    const { container } = render(<Kit {...ROWS} />)
    const item = (n: string) => container.querySelector(`[data-kit-item="${n}"]`)
    expect(item('UnitLine')?.textContent).toContain('kind-dev')
    expect(item('UnitLine')?.textContent).toContain('1 of 2 nodes running')
    const auto = [...(item('AutoToggle')?.querySelectorAll('button') ?? [])]
    expect(auto.map(b => b.className.includes('t-accent'))).toEqual([true, false, false])
    expect(auto.map(b => b.getAttribute('aria-disabled'))).toEqual([null, null, 'true'])
    expect(item('DevkubeWideRow')?.textContent).toContain('held by DEMO-102')
  })

  it('replays a keyframe: its animated node is mounted again', () => {
    const { container } = render(<Kit {...MOTION} />)
    const before = container.querySelector('[data-kit-anim="pulse"]')
    expect(container.querySelectorAll('[data-kit-anim="pulse"]').length).toBe(1)
    fireEvent.click(screen.getByLabelText('Replay pulse'))
    const after = container.querySelector('[data-kit-anim="pulse"]')
    expect(after).not.toBeNull()
    expect(after).not.toBe(before)
  })

  it('turns Replay inert while motion is off', () => {
    at('?motion=off')
    const { container } = render(<Kit {...MOTION} />)
    expect(container.querySelector('[data-motion="off"]')).not.toBeNull()
    expect(screen.getByRole('switch', { name: /^Motion/ }).getAttribute('aria-checked')).toBe('false')
    expect(screen.getByLabelText('Replay pulse').getAttribute('aria-disabled')).toBe('true')
  })

  it('shows one theme, the one picked', () => {
    at('?theme=light')
    const { container } = render(<Kit {...MOTION} />)
    expect(container.querySelectorAll('[data-kit-theme="dark"]').length).toBe(0)
    expect(container.querySelectorAll('[data-kit-theme="light"]').length).toBe(KEYFRAMES.length)
    expect(screen.getByRole('radio', { name: 'Light' }).getAttribute('aria-checked')).toBe('true')
  })
})
