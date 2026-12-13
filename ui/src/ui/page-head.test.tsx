import type { ComponentProps, ReactNode } from 'react'

import { Blocks, Bot } from 'lucide-react'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PanelContext } from '../lib/route'
import { updateTrail } from '../lib/update-trail'
import { type Crumb, CrumbsContext, HeadChips, PageHead, PageMenuContext } from './page-head'

import type { MenuItem } from './menu'

let back: ReturnType<typeof vi.spyOn>

const CONFIG: Crumb[] = [
  { label: 'Patrol', to: ['patrol'] },
  { label: 'App', to: ['patrol', 'feature', 'app'] },
]

const THREE: Crumb[] = [
  { label: 'Patrol', to: ['patrol'] },
  { label: 'Critters', to: ['patrol', 'critters'] },
  { label: 'Guard', to: ['patrol', 'critters', 'guard'] },
]

const DEEP: Crumb[] = [...THREE, { label: 'Notes', to: ['patrol', 'critters', 'guard', 'notes'] }]

function stubNavigation(prev: string | null, canGoBack = true) {
  vi.stubGlobal('NavigateEvent', class {})
  vi.stubGlobal('navigation', {
    canGoBack,
    currentEntry: { index: 1 },
    entries: () => [prev === null ? {} : { url: location.origin + '/' + prev }, { url: location.origin + '/#/config' }],
  })
}

function inPanel(ui: ReactNode) {
  return render(<PanelContext.Provider value={true}>{ui}</PanelContext.Provider>)
}

function clickBack() {
  inPanel(<PageHead title="Config" crumbs={CONFIG} />)
  return fireEvent.click(screen.getByRole('link', { name: 'Back' }))
}

const hrefOf = (name: string) => screen.getByRole('link', { name }).getAttribute('href')

beforeEach(() => {
  back = vi.spyOn(history, 'back').mockImplementation(() => {})
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  back.mockRestore()
})

describe('PageHead crumbs', () => {
  it('links each crumb to its route', () => {
    render(<PageHead title="Config" crumbs={CONFIG} />)
    expect(hrefOf('Patrol')).toBe('#/patrol')
    expect(hrefOf('App')).toBe('#/patrol/feature/app')
  })

  it('points the panel arrow at the last crumb with its anchor', () => {
    inPanel(<PageHead title="Config" crumbs={[{ label: 'Patrol', to: ['patrol'], anchor: 'patrol-engine' }]} />)
    expect(hrefOf('Back')).toBe('#/patrol#patrol-engine')
    expect(hrefOf('Patrol')).toBe('#/patrol#patrol-engine')
  })

  it('draws neither the arrow nor the nav for an empty chain', () => {
    for (const panel of [false, true]) {
      render(
        <PanelContext.Provider value={panel}>
          <PageHead title="Tasks" crumbs={[]} />
        </PanelContext.Provider>,
      )
      expect(screen.queryByRole('link')).toBeNull()
      expect(screen.queryByRole('navigation')).toBeNull()
      cleanup()
    }
  })

  it('takes the chain from the context when no prop is given', () => {
    inPanel(
      <CrumbsContext.Provider value={CONFIG}>
        <PageHead title="Config" />
      </CrumbsContext.Provider>,
    )
    expect(hrefOf('App')).toBe('#/patrol/feature/app')
    expect(hrefOf('Back')).toBe('#/patrol/feature/app')
  })

  it('draws crumbs and title on one line at wide', () => {
    render(
      <PanelContext.Provider value={false}>
        <PageHead title="Config" crumbs={CONFIG} />
      </PanelContext.Provider>,
    )
    const nav = screen.getByRole('navigation', { name: 'Breadcrumbs' })
    const h1 = screen.getByRole('heading', { level: 1 })
    expect(nav.parentElement).toBe(h1.parentElement)
    expect(hrefOf('Patrol')).toBe('#/patrol')
    expect(hrefOf('App')).toBe('#/patrol/feature/app')
  })

  it('drops the Back arrow at wide', () => {
    render(
      <PanelContext.Provider value={false}>
        <PageHead title="Config" crumbs={CONFIG} />
      </PanelContext.Provider>,
    )
    expect(screen.queryByRole('link', { name: 'Back' })).toBeNull()
  })

  it('draws crumbs and title on one line in a panel', () => {
    inPanel(<PageHead title="Security" crumbs={DEEP} />)
    const nav = screen.getByRole('navigation', { name: 'Breadcrumbs' })
    expect(nav.parentElement).toBe(screen.getByRole('heading', { level: 1 }).parentElement)
    expect(screen.queryByRole('link', { name: 'Critters' })).toBeNull()
    expect(screen.getByTitle('Critters › Guard').textContent).toBe('…')
    expect(hrefOf('Patrol')).toBe('#/patrol')
    expect(hrefOf('Notes')).toBe('#/patrol/critters/guard/notes')
  })

  it('keeps three levels whole in a panel', () => {
    inPanel(<PageHead title="Security" crumbs={THREE} />)
    expect(hrefOf('Critters')).toBe('#/patrol/critters')
    expect(screen.queryByText('…')).toBeNull()
  })

  it('shows every level at wide', () => {
    render(
      <PanelContext.Provider value={false}>
        <PageHead title="Security" crumbs={DEEP} />
      </PanelContext.Provider>,
    )
    expect(hrefOf('Critters')).toBe('#/patrol/critters')
    expect(screen.queryByText('…')).toBeNull()
  })
})

describe('PageHead icon crumbs', () => {
  const ICONS: Crumb[] = [
    { label: 'Patrol', to: ['patrol'], icon: Bot },
    { label: 'App', to: ['patrol', 'feature', 'app'], icon: Blocks },
  ]
  const overflow = (over: boolean) => {
    vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(over ? 300 : 100)
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(200)
  }
  const heads = {
    flat: (chain: Crumb[]) => <PageHead title="Config" crumbs={chain} />,
    stacked: (chain: Crumb[]) => <PageHead stack title="Config" crumbs={chain} lead={<span>core</span>} />,
  }

  afterEach(() => vi.restoreAllMocks())

  for (const [name, head] of Object.entries(heads)) {
    it(`collapses all but the last crumb to icons on overflow in the ${name} head`, () => {
      overflow(true)
      render(head(ICONS))
      const first = screen.getByRole('link', { name: 'Patrol' })
      expect(first.getAttribute('href')).toBe('#/patrol')
      expect(first.getAttribute('title')).toBe('Patrol')
      expect(first.textContent).toBe('')
      expect(first.querySelector('svg')).not.toBeNull()
      const last = screen.getByRole('link', { name: 'App' })
      expect(last.textContent).toBe('App')
      expect(last.querySelector('svg')).not.toBeNull()
      expect(screen.getByText('App').classList.contains('truncate')).toBe(true)
    })

    it(`keeps icon and text when the ${name} head fits`, () => {
      overflow(false)
      render(head(ICONS))
      for (const label of ['Patrol', 'App']) {
        const link = screen.getByRole('link', { name: label })
        expect(link.textContent).toBe(label)
        expect(link.querySelector('svg')).not.toBeNull()
      }
    })
  }

  describe('stacked line 1 layout', () => {
    // The left block sits at 55 and is 20 high; the right block's top is `rightTop`.
    const layout = (rightTop: number) => {
      vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(100)
      vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(200)
      vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(20)
      vi.spyOn(HTMLElement.prototype, 'offsetTop', 'get').mockImplementation(function (this: HTMLElement) {
        return this.classList.contains('ml-auto') ? rightTop : 55
      })
      render(<PageHead stack title="Config" crumbs={ICONS} right={<button>Stop</button>} />)
    }

    it('keeps text crumbs when the right block is centred on the same row', () => {
      layout(57)
      expect(screen.getByRole('link', { name: 'Patrol' }).textContent).toBe('Patrol')
    })

    it('shrinks the crumbs when the right block wraps below', () => {
      layout(80)
      expect(screen.getByRole('link', { name: 'Patrol' }).textContent).toBe('')
    })
  })

  it('notes only a changed overflow', () => {
    // Past the trail's window, so the notes of earlier cases are gone.
    vi.useFakeTimers({ now: Date.now() + 10_000 })
    overflow(false)
    const { rerender } = render(<PageHead title="Config" crumbs={ICONS} />)
    expect(updateTrail()).toBe('')
    overflow(true)
    rerender(<PageHead title="Config 2" crumbs={ICONS} />)
    expect(updateTrail()).toBe('PageHead.useOverflow×1')
    rerender(<PageHead title="Config 3" crumbs={ICONS} />)
    expect(updateTrail()).toBe('PageHead.useOverflow×1')
    vi.useRealTimers()
  })

  it('lets the nav shrink so a long last crumb truncates without fit', () => {
    overflow(false)
    render(<PageHead title="Config" crumbs={ICONS} />)
    expect(screen.getByRole('navigation', { name: 'Breadcrumbs' }).className).toContain('min-w-0')
    expect(screen.getByText('App').className).toContain('truncate')
  })

  it('keeps a crumb without an icon as text on overflow', () => {
    overflow(true)
    render(
      <PageHead
        title="Config"
        crumbs={[{ label: 'Plain', to: ['p'] }, ICONS[0], { label: 'App', to: ['patrol', 'feature', 'app'] }]}
      />,
    )
    expect(screen.getByRole('link', { name: 'Plain' }).textContent).toBe('Plain')
    expect(screen.getByRole('link', { name: 'Patrol' }).textContent).toBe('')
  })

  it('shrinks only non-last crumbs and keeps the panel fold', () => {
    overflow(true)
    const chain = [
      ...ICONS,
      { label: 'Guard', to: ['patrol', 'critters', 'guard'], icon: Bot },
      { label: 'Notes', to: ['n'], icon: Bot },
    ]
    inPanel(<PageHead title="Security" crumbs={chain} />)
    expect(screen.getByTitle('App › Guard').textContent).toBe('…')
    expect(screen.getByRole('link', { name: 'Patrol' }).textContent).toBe('')
    expect(screen.getByRole('link', { name: 'Notes' }).textContent).toBe('Notes')
  })
})

describe('PageHead back arrow', () => {
  it('steps back when the previous entry is an ancestor of the target', () => {
    stubNavigation('#/patrol')
    expect(clickBack()).toBe(false)
    expect(back).toHaveBeenCalledTimes(1)
  })

  it('steps back when the previous entry is the target or under it', () => {
    stubNavigation('#/patrol/feature/app')
    expect(clickBack()).toBe(false)
    expect(back).toHaveBeenCalledTimes(1)
  })

  it('steps back for an unrelated previous entry', () => {
    stubNavigation('#/tasks')
    expect(clickBack()).toBe(false)
    expect(back).toHaveBeenCalledTimes(1)
  })

  it('steps back when the previous entry is an issue page', () => {
    stubNavigation('#/patrol/feature/app/issue/12')
    expect(clickBack()).toBe(false)
    expect(back).toHaveBeenCalledTimes(1)
  })

  it('follows the link when there is no history', () => {
    stubNavigation('#/patrol', false)
    clickBack()
    expect(back).not.toHaveBeenCalled()
  })

  it('follows the link when the previous entry is another path', () => {
    stubNavigation('#/patrol')
    vi.stubGlobal('navigation', {
      canGoBack: true,
      currentEntry: { index: 1 },
      entries: () => [{ url: location.origin + '/other#/patrol' }, { url: location.origin + '/#/config' }],
    })
    clickBack()
    expect(back).not.toHaveBeenCalled()
  })

  it('follows the link when the previous entry is another origin', () => {
    stubNavigation('#/patrol')
    vi.stubGlobal('navigation', {
      canGoBack: true,
      currentEntry: { index: 1 },
      entries: () => [{ url: 'http://example.com/#/patrol' }, { url: location.origin + '/#/config' }],
    })
    clickBack()
    expect(back).not.toHaveBeenCalled()
  })

  it('keeps the link for modifier and middle clicks', () => {
    stubNavigation('#/tasks')
    inPanel(<PageHead title="Config" crumbs={CONFIG} />)
    const link = screen.getByRole('link', { name: 'Back' })
    for (const init of [{ metaKey: true }, { ctrlKey: true }, { shiftKey: true }, { altKey: true }, { button: 1 }]) {
      fireEvent.click(link, init)
    }
    expect(back).not.toHaveBeenCalled()
  })
})

describe('HeadChips', () => {
  it('drops falsy items and chips the rest', () => {
    const { container } = render(<HeadChips items={[null, false, '', 'a', <span key="b">b</span>]} />)
    const chips = [...container.children]
    expect(chips.map(c => c.textContent)).toEqual(['a', 'b'])
    expect(chips.every(c => c.className.includes('bg-hover'))).toBe(true)
  })
})

describe('PageHead flat', () => {
  it('puts the meta on its own line under the title line', () => {
    const { container } = render(<PageHead title="Config" crumbs={CONFIG} meta={<span>core</span>} />)
    const root = container.firstElementChild
    const [first, meta] = [...(root?.children ?? [])]
    expect(first.querySelector('h1')).not.toBeNull()
    expect(first.querySelector('nav')).not.toBeNull()
    expect(first.textContent).not.toContain('core')
    expect(meta.textContent).toBe('core')
    expect(meta.className).not.toContain('truncate')
  })

  it('draws no meta line without meta', () => {
    const { container } = render(<PageHead title="Config" crumbs={CONFIG} />)
    expect(container.firstElementChild?.children).toHaveLength(1)
  })
})

describe('PageHead page menu', () => {
  const PIN: MenuItem = { label: 'Copy link', onSelect: () => {} }
  const heads = {
    flat: (props: Partial<ComponentProps<typeof PageHead>> = {}) => (
      <PageHead title="Config" crumbs={CONFIG} {...props} />
    ),
    stacked: (props: Partial<ComponentProps<typeof PageHead>> = {}) => (
      <PageHead stack title="Config" crumbs={CONFIG} {...props} />
    ),
  }
  const withMenu = (ui: ReactNode, items: MenuItem[] = [PIN]) =>
    render(<PageMenuContext.Provider value={items}>{ui}</PageMenuContext.Provider>)
  const open = () => fireEvent.pointerDown(screen.getByRole('button', { name: 'More' }), { button: 0, ctrlKey: false })
  const rows = () => [...screen.getByRole('menu').children].map(i => i.textContent)

  for (const [name, head] of Object.entries(heads)) {
    it(`draws no ⋯ for an empty context in the ${name} head`, () => {
      withMenu(head(), [])
      expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
    })

    it(`ends line 1 of the ${name} head with ⋯ listing the context item`, () => {
      const { container } = withMenu(head())
      const first = container.firstElementChild?.firstElementChild
      const more = screen.getByRole('button', { name: 'More' })
      expect(first?.contains(more)).toBe(true)
      expect(first?.lastElementChild?.contains(more)).toBe(true)
      open()
      expect(rows()).toEqual(['Copy link'])
    })

    it(`hides ⋯ in the ${name} head with menu={false}`, () => {
      withMenu(head({ menu: false }))
      expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
    })

    it(`shows the act's button and lists its row before the context item in the ${name} head`, () => {
      withMenu(head({ acts: [{ label: 'Refresh', button: <button>Refresh</button> }] }))
      expect(screen.getByRole('button', { name: 'Refresh' })).toBeTruthy()
      open()
      expect(rows()).toEqual(['Refresh', 'Copy link'])
    })

    it(`draws no ⋯ for a button act without a context item in the ${name} head`, () => {
      withMenu(head({ acts: [{ label: 'Refresh', button: <button>Refresh</button> }] }), [])
      expect(screen.getByRole('button', { name: 'Refresh' })).toBeTruthy()
      expect(screen.queryByRole('button', { name: 'More' })).toBeNull()
    })
  }
})

describe('PageHead stack', () => {
  const title = 'A long title that would be cut to one line in the flat head and must read whole here'

  it('puts crumbs, lead and right on line 1, the whole title on line 2 and the meta on line 3', () => {
    const { container } = render(
      <PageHead
        stack
        title={title}
        crumbs={CONFIG}
        lead={<span>#7</span>}
        right={<button>Stop</button>}
        meta={[<span key="a">working</span>, <span key="b">S</span>]}
      />,
    )
    const [first, h1, meta] = [...(container.firstElementChild?.children ?? [])]
    expect(first.querySelector('nav')?.textContent).toContain('App')
    expect(first.textContent).toContain('#7')
    expect(first.querySelector('button')?.textContent).toBe('Stop')
    expect(h1.tagName).toBe('H1')
    expect(h1.textContent).toBe(title)
    expect(meta.textContent).toBe('workingS')
  })

  it('leaves the title unclamped and the meta wrapping', () => {
    const { container } = render(<PageHead stack title={title} crumbs={CONFIG} meta={<span>x</span>} />)
    const h1 = container.querySelector('h1')
    expect(h1?.className).not.toMatch(/truncate|line-clamp/)
    expect(h1?.className).toContain('break-words')
    expect(h1?.nextElementSibling?.className).toContain('flex-wrap')
  })

  it('draws no meta line without meta', () => {
    const { container } = render(<PageHead stack title="T" crumbs={CONFIG} />)
    expect(container.firstElementChild?.children).toHaveLength(2)
  })
})
