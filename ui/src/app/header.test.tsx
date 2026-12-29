import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { TEST_NICKS, testBoard } from '../fixtures/test-board'
import { updateTrail } from '../lib/update-trail'
import { freezeTrailClock } from '../test-clock'
import { Header } from './header'
import { NAV, navActive } from './nav'

import type { Cause, FeatureRow, Job } from '../api/web'
import type { Board, IssueRow } from '../lib/types'

const runMock = vi.hoisted(() => vi.fn())
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), run: runMock }))

const LINK = { connected: true, stale: false }

const label = (el: Element) => (el.getAttribute('aria-label') ?? '').split(/[,:]/)[0].trim()

describe('Header', () => {
  it('reads Patrol, the feature labels, then the merged control, ⌘K, ⤢', () => {
    const b = testBoard({ stale: true })
    const { container } = render(<Header panel route={['tasks']} b={b} link={LINK} onPalette={() => {}} />)
    const items = container.querySelectorAll('nav > a, header button')
    expect([...items].map(label)).toEqual([
      'Patrol',
      'Issues',
      'Tasks',
      'Reviews',
      'Available',
      'Command palette (⌘K)',
      'Switch to Bridge',
    ])
  })

  it('draws the keycaps of its keys in Bridge only, and answers none while still', () => {
    const at = (panel: boolean, still?: boolean) => {
      const { container, unmount } = render(
        <Header panel={panel} still={still} route={['tasks']} b={testBoard()} link={LINK} onPalette={() => {}} />,
      )
      const caps = [...container.querySelectorAll('kbd')].map(k => k.textContent)
      fireEvent.keyDown(document.body, { key: 'u', code: 'KeyU' })
      const open = !!screen.queryByRole('menu')
      unmount()
      return { caps, open }
    }
    expect(at(true)).toEqual({ caps: [], open: false })
    const live = at(false)
    expect(live.caps.slice(0, 4)).toEqual(['1', '2', '3', '4'])
    expect(live.caps).toContain('u')
    expect(live.open).toBe(true)
    expect(at(false, true).open).toBe(false)
  })

  describe('the Lookout and Bridge switch', () => {
    beforeEach(() => runMock.mockClear())
    afterEach(() => {
      history.replaceState(null, '', '/')
      document.head.querySelectorAll('meta[name^="patrol-"]').forEach(m => m.remove())
    })

    const tapSwitch = (panel: boolean) => {
      const { container, unmount } = render(
        <Header panel={panel} route={['task', 'K-1']} b={testBoard()} link={LINK} onPalette={() => {}} />,
      )
      const button = container.querySelector<HTMLButtonElement>('[aria-label^="Switch to"]')
      button?.click()
      unmount()
      return button?.getAttribute('aria-label') ?? null
    }

    it('switches Lookout to Bridge on the route', () => {
      expect(tapSwitch(true)).toBe('Switch to Bridge')
      expect(runMock).toHaveBeenCalledWith('bridge', { route: 'task/K-1' })
    })

    it('switches the Bridge tab back to Lookout on the route', () => {
      history.replaceState(null, '', '/?in=cmux&bridge')
      expect(tapSwitch(false)).toBe('Switch to Lookout')
      expect(runMock).toHaveBeenCalledWith('lookout', { route: 'task/K-1' })
    })

    it('switches the Bridge tab to Lookout on ⌥z outside a text field, with no ⌘K button', () => {
      history.replaceState(null, '', '/?in=cmux&bridge')
      render(<Header panel={false} route={['task', 'K-1']} b={testBoard()} link={LINK} onPalette={() => {}} />)
      expect(screen.queryByRole('button', { name: 'Command palette (⌘K)' })).toBeNull()
      const press = (at: Element, altKey: boolean) => fireEvent.keyDown(at, { code: 'KeyZ', key: 'z', altKey })
      const field = document.body.appendChild(document.createElement('input'))
      field.focus()
      press(field, true)
      field.remove()
      press(document.body, false)
      expect(runMock).not.toHaveBeenCalled()
      press(document.body, true)
      expect(runMock).toHaveBeenCalledExactlyOnceWith('lookout', { route: 'task/K-1' })
    })

    it('draws none in Bridge outside the Bridge tab or on a full phone', () => {
      expect(tapSwitch(false)).toBeNull()
      for (const [name, content] of [
        ['patrol-entry', 'tailnet'],
        ['patrol-transport', 'serve'],
        ['patrol-token', 'tok'],
      ]) {
        const meta = document.createElement('meta')
        meta.name = name
        meta.content = content
        document.head.append(meta)
      }
      expect(tapSwitch(true)).toBeNull()
      history.replaceState(null, '', '/?in=cmux&bridge')
      expect(tapSwitch(false)).toBeNull()
      expect(runMock).not.toHaveBeenCalled()
    })

    it('draws no label on the current tab of a full phone, keeping its name', () => {
      for (const [name, content] of [
        ['patrol-entry', 'tailnet'],
        ['patrol-transport', 'serve'],
        ['patrol-token', 'tok'],
      ]) {
        const meta = document.createElement('meta')
        meta.name = name
        meta.content = content
        document.head.append(meta)
      }
      const { container } = render(<Header panel route={['tasks']} b={testBoard()} link={LINK} onPalette={() => {}} />)
      const current = container.querySelector('nav a[aria-current="page"]')
      expect(current?.textContent).not.toContain('Tasks')
      expect(current && label(current)).toBe('Tasks')
    })
  })

  it('reads the feature labels before the board loads', () => {
    const { container } = render(<Header panel route={['tasks']} b={null} link={LINK} onPalette={() => {}} />)
    const items = container.querySelectorAll('nav > a')
    expect([...items].map(label).slice(1)).toEqual(['Issues', 'Tasks', 'Reviews'])
  })

  it('marks Patrol on Critters, a member and the old team, gallery and Critters sections', () => {
    for (const route of [['patrol', 'critters', 'keeper'], ['critters', 'keeper'], ['team'], ['gallery']])
      expect(navActive(route)).toBe('patrol')
  })

  it('sends an unknown section and a task to Tasks', () => {
    expect(navActive(['workspaces'])).toBe('tasks')
    expect(navActive(['unknown'])).toBe('tasks')
    expect(navActive(['task', 'K-1'])).toBe('tasks')
  })

  it('draws a plain separator dot between Patrol and Issues', () => {
    const { container } = render(<Header panel route={['tasks']} b={testBoard()} link={LINK} onPalette={() => {}} />)
    const nav = container.querySelector('nav')
    const kids = [...(nav?.children ?? [])]
    const sep = kids[1]
    expect(kids[0].getAttribute('href')).toBe('#/patrol')
    expect(kids[2].getAttribute('href')).toBe('#/issues')
    expect(sep.tagName).toBe('SPAN')
    expect(sep.querySelector('a')).toBeNull()
    expect(sep.getAttribute('title')).toBeNull()
    expect(sep.getAttribute('aria-label')).toBeNull()
    expect(sep.getAttribute('aria-current')).toBeNull()
    expect(sep.querySelector('[role="img"]')).toBeNull()
    expect(sep.querySelector('span')?.className).toContain('bg-faint')
    expect(sep.innerHTML).not.toMatch(/\bt-(work|fail|idle|you)\b/)
  })

  describe('lost link', () => {
    it('draws Unplug on Patrol without its dot and fades the other items', () => {
      const { container } = render(
        <Header
          panel
          route={['tasks']}
          b={testBoard()}
          link={{ connected: false, stale: false }}
          onPalette={() => {}}
        />,
      )
      const patrol = container.querySelector('nav a[href="#/patrol"]')
      const icon = patrol?.querySelector('svg')
      expect(icon?.getAttribute('class')).toContain('lucide-unplug')
      expect(icon?.getAttribute('class')).toContain('text-fail')
      expect(patrol?.querySelector('[role="img"]')).toBeNull()
      expect(patrol?.getAttribute('title')).toMatch(/patrol is not answering/)
      expect(patrol?.className).not.toContain('opacity-40')
      const others = [...container.querySelectorAll('nav > a')].filter(a => a !== patrol)
      expect(others).toHaveLength(NAV.length - 1)
      for (const a of others) expect(a.className).toContain('opacity-40')
    })
  })

  describe('leader marks', () => {
    const leaders = [
      { role: 'foreman', name: TEST_NICKS.foreman, intake: true, slots: 4, used: 1, busy: 1, cards: [] },
      { role: 'inspector', name: TEST_NICKS.inspector, intake: false, slots: 2, used: 0, busy: 0, cards: [] },
    ]

    const draw = (b: Board) => {
      const { container } = render(<Header panel route={['patrol']} b={b} link={LINK} onPalette={() => {}} />)
      const a = (id: string) => container.querySelector(`a[href="#/${id}"]`)
      return { a, now: (id: string) => a(id)?.querySelector('[data-now]')?.getAttribute('data-now') }
    }
    const feature = (name: string, x: Partial<FeatureRow> = {}): FeatureRow => ({ name, live: true, ready: true, ...x })

    it('puts the dot on each leader icon, working while it holds work, grey while it sleeps', () => {
      const { a, now } = draw(testBoard({ leaders: [{ ...leaders[0], running: true }, leaders[1]] }))
      expect(now('tasks')).toBe('busy')
      expect(a('tasks')?.querySelector('.animate-pulse')).not.toBeNull()
      expect(now('issues')).toBe('sleep')
      expect(a('issues')?.querySelector('.t-idle')).not.toBeNull()
    })

    it('crosses a leader out while its feature is not live', () => {
      const { a, now } = draw(testBoard({ leaders, features: [feature('tasks', { live: false, ready: false })] }))
      expect(a('tasks')?.querySelector('[data-off="not-live"]')).not.toBeNull()
      expect(now('tasks')).toBeUndefined()
      expect(a('tasks')?.querySelector('svg.lucide-pause')).toBeNull()
    })

    it('pauses a leader instead of the dot while its feature is not ready or its intake is off', () => {
      const { a, now } = draw(testBoard({ leaders, features: [feature('tasks', { ready: false })] }))
      expect(a('tasks')?.querySelector('[data-off="not-ready"] svg.lucide-pause')).not.toBeNull()
      expect(a('reviews')?.querySelector('[data-off="intake-off"] svg.lucide-pause')).not.toBeNull()
      expect(now('tasks')).toBeUndefined()
      expect(now('reviews')).toBeUndefined()
    })

    it('puts the leader tip in the tab title', () => {
      const { a } = draw(testBoard({ leaders }))
      expect(a('tasks')?.getAttribute('title')).toBe('Tasks · intake on\nIn work 1/4')
    })

    it('keeps the label in the title of the current tab', () => {
      const b = testBoard({ leaders })
      const { container } = render(<Header panel route={['issues']} b={b} link={LINK} onPalette={() => {}} />)
      expect(container.querySelector('a[href="#/issues"]')?.getAttribute('title')?.startsWith('Issues')).toBe(true)
    })

    it.each([
      [0, null],
      [3, '3'],
      [140, '99+'],
    ])('counts %i Garage causes on the Patrol icon as %s', (n, text) => {
      const causes = Array.from({ length: n }, (_, i): Cause => ({
        kind: 'problem',
        what: 'c' + i,
        why: '',
        fix: { kind: 'none' },
      }))
      const { a } = draw(testBoard({ causes }))
      expect(a('patrol')?.querySelector('.badge-t.t-idle')?.textContent ?? null).toBe(text)
    })

    it('tips Patrol with the summary, not the old failure line', () => {
      const jobs: Job[] = [{ name: 'mrs', label: 'MRs', owner: 'patrol', does: [], state: 'error', every: '1m' }]
      const { a } = draw(testBoard({ jobs }))
      expect(a('patrol')?.getAttribute('title')).toContain('Failing: MRs')
      expect(a('patrol')?.getAttribute('title')).not.toContain('a check or command failed')
      expect(a('patrol')?.getAttribute('aria-label')).not.toContain('a check or command failed')
    })

    it('counts what waits for the user on a ringed tint', () => {
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      const issues = [{ id: 7, state: 'asking', text: 'Which repo?' } as IssueRow]
      const b = testBoard({ steward: { issues } })
      const { container } = render(<Header panel route={['patrol']} b={b} link={LINK} onPalette={() => {}} />)
      const badge = container.querySelector('a[href="#/issues"] .badge-t')
      expect(badge?.textContent).toBe('1')
      expect(badge?.className).toContain('t-you')
    })
  })

  describe('still and flash', () => {
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView')

    beforeEach(() => scroll.mockClear())

    it('scrolls the current item into view, and with still neither scrolls nor sticks', () => {
      const props = { panel: true, route: ['patrol'], b: testBoard(), link: LINK, onPalette: () => {} }
      const live = render(<Header {...props} />)
      expect(scroll).toHaveBeenCalledTimes(1)
      expect(live.container.querySelector('header')?.className).toContain('sticky')
      live.unmount()

      scroll.mockClear()
      const still = render(<Header {...props} still />)
      expect(scroll).not.toHaveBeenCalled()
      const header = still.container.querySelector('header')
      expect(header?.className).toContain('relative')
      expect(header?.className).not.toContain('sticky')
    })

    it('draws the flash it is given in place of the journal’s', () => {
      const { container } = render(
        <Header
          panel
          route={['tasks']}
          b={testBoard()}
          link={LINK}
          onPalette={() => {}}
          flash={{ patrol: 'ok', issues: 'fail' }}
        />,
      )
      const now = (id: string) => container.querySelector(`a[href="#/${id}"] [data-now]`)?.getAttribute('data-now')
      expect(now('patrol')).toBe('ok')
      expect(now('issues')).toBe('fail')
    })
  })
})

describe('Header in the update trail', () => {
  afterEach(() => vi.unstubAllGlobals())

  const noted = (name: string) => Number(updateTrail().split(`${name}×`)[1]?.split(',')[0] ?? 0)

  // Stubs ResizeObserver; the result runs every observer made.
  const firingResize = () => {
    const runs: (() => void)[] = []
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(run: () => void) {
          runs.push(run)
        }
        observe() {}
        disconnect() {}
      },
    )
    return () => runs.forEach(run => run())
  }

  it('notes a changed overflow flag only', () => {
    freezeTrailClock()
    const fire = firingResize()
    const scroll = vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(0)
    render(<Header panel route={['tasks']} b={testBoard()} link={LINK} onPalette={() => {}} />)
    const before = noted('Header')
    act(fire)
    expect(noted('Header')).toBe(before)
    scroll.mockReturnValue(500)
    act(fire)
    act(fire)
    expect(noted('Header')).toBe(before + 1)
    scroll.mockRestore()
  })

  it('masks the nav at 390px only while a link lies past its right edge', () => {
    firingResize()
    const scroll = vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(500)
    const client = vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(390)
    try {
      const { container } = render(
        <Header panel route={['reviews']} b={testBoard()} link={LINK} onPalette={() => {}} />,
      )
      const nav = container.querySelector('nav')
      if (!nav) throw new Error('no nav')
      const masked = () => nav.className.includes('mask-image')
      expect(masked()).toBe(true)
      nav.scrollLeft = 110
      act(() => void nav.dispatchEvent(new Event('scroll')))
      expect(masked()).toBe(false)
    } finally {
      scroll.mockRestore()
      client.mockRestore()
    }
  })
})
