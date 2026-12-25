import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { testBoard } from '../fixtures/test-board'
import { stubLayout } from '../fixtures/test-layout'
import { LayoutContext, PanelContext } from '../lib/panel'
import { BoardFixture } from '../lib/store'
import { PartAskBlock } from '../pages/task/part-asks'
import { Hero } from '../scene/hero'
import { Cmd, KeyOutward } from '../ui/cmd'
import { DeskFooter, DeskMenu } from '../ui/desk'
import { Menu } from '../ui/menu'
import { TabStrip } from '../ui/tab-strip'
import { HeroMenu, PageFooter, PageKeys, PageMenu } from './block-layer'
import {
  blockKey,
  blockKeys,
  focusedBlock,
  frameBlock,
  frameFirst,
  guardHeldKeys,
  guardSpace,
  holdHeroStop,
  leaveField,
  pageKeys,
  stepOverMenus,
  upLevel,
  useFocusedBlock,
  useHasCrew,
  type At,
} from './blocks'
import { useShortcuts } from './hooks'
import { watchKeys } from './key-echo'
import { KeyList } from './keys'
import { pageActs } from './page-acts'
import { type Walk } from './walk'

import type { ItemView } from '../lib/cards'
import type { ActList } from '../ui/menu'

const runMock = vi.hoisted(() => vi.fn(() => Promise.resolve(true)))
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), run: runMock }))

const onHero = vi.fn()
const press = (code: string, more: KeyboardEventInit = {}) =>
  blockKey(new KeyboardEvent('keydown', { code, ...more }), onHero)
function Footer() {
  const on = useFocusedBlock()
  const crew = useHasCrew()
  return <DeskFooter block={on?.block ?? ''} keys={on ? blockKeys(on, crew) : []} />
}
const framed = () => (document.activeElement instanceof HTMLElement ? document.activeElement.dataset.pageBlock : null)
const focused = () => document.activeElement?.id
const at = (id: string) => document.getElementById(id) ?? document.body

const HERO =
  '<div data-page-block="hero"><header data-page-bar><a id="tab" href="#/tasks">Tasks</a></header><a id="spot" href="#/x">s</a><div data-key-acts><button id="act">New</button></div><div data-page-block="asks"><button id="ask">#5</button></div><div data-page-block="crew"><button data-crew-agent="a" id="agent">a</button></div></div>'
const LIST =
  '<div data-page-block="list"><button id="r1" data-list-row>1</button><button id="r2" data-list-row aria-current="true">2</button></div>'
const RECORD =
  '<div id="detail" data-desk-detail tabindex="-1"><div data-page-block="record"><button data-desk-skip>tab</button><div id="first" data-record-row tabindex="-1"></div></div></div>'
const ACTIVITY = '<div data-page-block="activity"><button id="feed">f</button></div>'

beforeEach(() => {
  stubLayout()
  document.body.innerHTML = `${HERO}<div data-desk>${LIST}${RECORD}</div>${ACTIVITY}`
})
afterEach(() => {
  cleanup()
  document.body.innerHTML = ''
  localStorage.clear()
  vi.clearAllMocks()
})

describe('the frame', () => {
  const walk = (code: string) => {
    const seen = [framed()]
    for (let n = 0; n < 6; n++) {
      press(code)
      if (framed() !== seen.at(-1)) seen.push(framed())
    }
    return seen
  }

  it('walks the blocks of the page in order and stops at each end', () => {
    frameBlock('hero')
    expect(walk('ArrowDown')).toEqual(['hero', 'asks', 'crew', 'list', 'record', 'activity'])
    expect(walk('ArrowUp')).toEqual(['activity', 'record', 'list', 'crew', 'asks', 'hero'])
  })

  it('flashes the block a key frames and nudges it at the end of the page', () => {
    const marked = (mark: string) =>
      [...document.querySelectorAll<HTMLElement>(`[${mark}]`)].map(b => b.dataset.pageBlock)
    const stop = watchKeys(() => true)
    const listen = (e: KeyboardEvent) => void blockKey(e, onHero)
    addEventListener('keydown', listen)
    const key = (code: string) => fireEvent.keyDown(document.activeElement ?? document.body, { code })
    try {
      frameBlock('record', true)
      expect(marked('data-lit')).toEqual([])
      key('ArrowDown')
      expect([marked('data-lit'), marked('data-nudge')]).toEqual([['activity'], []])
      key('ArrowDown')
      expect([framed(), marked('data-nudge')]).toEqual(['activity', ['activity']])
      expect(document.querySelector('[data-nudge]')?.getAttribute('data-nudge')).toBe('down')
    } finally {
      removeEventListener('keydown', listen)
      stop()
    }
  })

  it('skips an absent block', () => {
    document.body.innerHTML = `${HERO}<div data-desk></div>${ACTIVITY}`
    expect(frameBlock('list')).toBe(false)
    frameBlock('hero')
    expect(walk('ArrowDown')).toEqual(['hero', 'asks', 'crew', 'activity'])
  })

  it('goes to the block that lies on the arrow’s side', () => {
    const box = (name: string, ...rect: [number, number, number, number]) =>
      vi
        .spyOn(document.querySelector(`[data-page-block="${name}"]`) ?? document.body, 'getBoundingClientRect')
        .mockReturnValue(new DOMRect(...rect))
    box('asks', 0, 100, 500, 40)
    box('crew', 500, 100, 500, 40)
    box('list', 0, 200, 400, 400)
    box('record', 410, 200, 590, 300)
    box('activity', 410, 510, 590, 90)
    frameBlock('asks')
    const codes = ['ArrowRight', 'ArrowRight', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'ArrowDown', 'ArrowUp']
    expect(codes.map(code => (press(code), framed()))).toEqual([
      'crew',
      'crew',
      'record',
      'list',
      'record',
      'activity',
      'record',
    ])
  })

  it('takes no mark of a page without a desk for a block', () => {
    const marks =
      '<div data-page-head><button>h</button></div><section data-block-root><button id="in">s</button></section><div data-sub-block="Your move"><button>m</button></div>'
    document.querySelector('[data-page-block="record"]')?.insertAdjacentHTML('beforeend', marks)
    document.querySelector('[data-desk]')?.insertAdjacentHTML('beforeend', marks.replace('id="in"', ''))
    frameBlock('list')
    expect(walk('ArrowDown')).toEqual(['list', 'record', 'activity'])
    expect(walk('ArrowUp')).toEqual(['activity', 'record', 'list', 'crew', 'asks', 'hero'])
    at('in').focus()
    upLevel()
    expect(framed()).toBe('record')
  })

  it.each([
    ['hero', 'act'],
    ['asks', 'ask'],
    ['crew', 'agent'],
    ['list', 'r2'],
    ['record', 'first'],
    ['activity', 'feed'],
  ] as const)('goes inside %s on Enter and back up to it', (block, inside) => {
    frameBlock(block)
    press('Enter', { repeat: true })
    expect(framed()).toBe(block)
    press('Enter')
    expect(focused()).toBe(inside)
    if (block === 'record') return
    upLevel()
    expect(framed()).toBe(block)
    upLevel()
    expect(framed()).toBe('list')
  })

  it('frames the list from the body and from the header', () => {
    upLevel()
    expect(framed()).toBe('list')
    at('tab').focus()
    upLevel()
    expect(framed()).toBe('list')
  })

  it('leaves no block a press can focus', () => {
    frameBlock('list')
    at('r1').focus()
    expect(document.querySelector('[data-page-block]:is([tabindex], [data-framed])')).toBeNull()
    expect(framed()).toBeUndefined()
  })

  const marked = () => document.querySelector<HTMLElement>('[data-framed]')?.dataset.pageBlock

  it('stays drawn while a menu holds the focus, until the focus lands elsewhere', () => {
    document.body.insertAdjacentHTML('beforeend', '<div id="menu" role="menu" tabindex="-1"></div>')
    frameBlock('crew')
    at('menu').focus()
    expect([framed(), marked()]).toEqual([undefined, 'crew'])
    frameBlock('crew')
    expect([framed(), marked()]).toEqual(['crew', 'crew'])
    at('menu').focus()
    at('r1').focus()
    expect(marked()).toBeUndefined()
  })

  it('takes the focus back from the key list', async () => {
    const list = (open: boolean) => <KeyList open={open} setOpen={() => {}} bridge main />
    const { rerender } = render(list(false))
    frameBlock('list')
    rerender(list(true))
    await waitFor(() => expect(screen.getByRole('dialog').contains(document.activeElement)).toBe(true))
    expect(marked()).toBe('list')
    rerender(list(false))
    await waitFor(() => expect(framed()).toBe('list'))
    expect(marked()).toBe('list')
  })

  it('offers c in the footer only while there is a crew', async () => {
    render(<Footer />)
    frameBlock('list')
    const footer = () => screen.getByRole('contentinfo').textContent
    await waitFor(() => expect(footer()).toContain('ccrew'))
    const crew = document.querySelector('[data-page-block="crew"]')
    crew?.removeAttribute('data-page-block')
    await waitFor(() => expect(footer()).not.toContain('ccrew'))
    crew?.setAttribute('data-page-block', 'crew')
    await waitFor(() => expect(footer()).toContain('ccrew'))
  })

  const spots = (...ids: string[]) => ids.map(id => `<div id="${id}" data-hero-stop tabindex="0">${id}</div>`).join('')

  // jsdom has no layout: left, top, width, height.
  const lay = (boxes: Record<string, [number, number, number, number]>) => {
    for (const [id, box] of Object.entries(boxes))
      vi.spyOn(at(id), 'getBoundingClientRect').mockReturnValue(new DOMRect(...box))
  }

  it('walks a desk hero’s buttons and spots', () => {
    at('act').insertAdjacentHTML('afterend', spots('s1', 's2'))
    at('s1').insertAdjacentHTML('beforeend', '<a id="nested" href="#/x">n</a>')
    lay({
      s1: [0, 0, 100, 60],
      nested: [10, 40, 30, 15],
      s2: [0, 70, 100, 60],
      act: [300, 10, 40, 20],
      spot: [600, 140, 40, 20],
    })
    at('act').focus()
    const codes = ['ArrowLeft', 'ArrowDown', 'ArrowDown', 'ArrowDown', 'ArrowRight', 'ArrowUp', 'ArrowRight']
    const seen = codes.map(code => (press(code), focused()))
    expect(seen).toEqual(['s1', 'nested', 's2', 'spot', 'spot', 's2', 'act'])
    const hints = () => {
      const on = focusedBlock()
      return on && blockKeys(on, false).map(k => k.keys)
    }
    expect(hints()).toEqual(['⏎', 'space', '←↑↓→', 'esc'])
    at('s1').focus()
    expect(hints()).toEqual(['space', '←↑↓→', 'esc'])
    at('s1').insertAdjacentHTML('afterend', '<a id="chip" href="#/x" data-hero-stop>chip</a>')
    at('chip').focus()
    expect(hints()).toEqual(['⏎', 'space', '←↑↓→', 'esc'])
    at('s1').focus()
    expect([press('Enter'), press('Space'), press('Space', { shiftKey: true })]).toEqual([false, true, true])
    at('ask').focus()
    expect([press('Space'), press('Space', { repeat: true })]).toEqual([true, true])
    expect(onHero.mock.calls).toEqual([[false], [false], [false]])
  })

  it('comes down from a head button far aside of everything below, and back up', () => {
    const buttons = ['fold', 'more', 'w1', 'w2'].map(id => `<button id="${id}">${id}</button>`).join('')
    document.body.innerHTML = `<main><section data-block-root>${buttons}</section></main>`
    lay({ fold: [900, 0, 20, 20], more: [860, 1, 20, 20], w1: [0, 40, 60, 60], w2: [70, 40, 60, 60] })
    const from = (id: string, code: string) => (at(id).focus(), press(code), focused())
    expect([from('fold', 'ArrowDown'), from('w2', 'ArrowUp')]).toEqual(['w2', 'more'])
    lay({ w2: [885, 2000, 10, 20] })
    expect([from('w2', 'ArrowLeft'), from('w2', 'ArrowRight')]).toEqual(['w2', 'w2'])
  })

  it('reaches every link of a row inside a spot', () => {
    at('act').insertAdjacentHTML('afterend', spots('s1'))
    const links = ['c1', 'c2', 'c3', 'c4']
    at('s1').insertAdjacentHTML('beforeend', links.map(id => `<a id="${id}" href="#/x">${id}</a>`).join(''))
    lay({
      s1: [0, 0, 300, 60],
      c1: [8, 30, 52, 20],
      c2: [64, 30, 52, 20],
      c3: [120, 30, 52, 20],
      c4: [176, 30, 52, 20],
    })
    const walk = (...codes: string[]) => (at('s1').focus(), codes.map(code => (press(code), focused())))
    const codes = ['ArrowLeft', 'ArrowLeft', 'ArrowLeft', 'ArrowRight', 'ArrowRight', 'ArrowRight']
    expect(walk(...codes)).toEqual(['c3', 'c2', 'c1', 'c2', 'c3', 'c4'])
    expect(walk('ArrowRight', 'ArrowUp')).toEqual(['c4', 's1'])
  })

  it('keeps the focus of a removed spot', async () => {
    at('act').insertAdjacentHTML('afterend', spots('s1', 's2', 's3'))
    const stop = holdHeroStop()
    const gone = async (id: string) => {
      at(id).remove()
      await Promise.resolve()
      return focused() || framed()
    }
    try {
      at('s2').focus()
      expect([await gone('s2'), await gone('s3'), await gone('s1')]).toEqual(['s3', 's1', 'hero'])
      at('act').insertAdjacentHTML('afterend', spots('s4'))
      at('s4').focus()
      const hero = at('s4').closest('[data-page-block="hero"]') ?? document.body
      hero.outerHTML = `<div data-page-block="hero">${spots('s5')}</div>`
      await Promise.resolve()
      expect(document.activeElement).toBe(document.body)
    } finally {
      stop()
    }
  })

  it('names the keys of the panel over the desk', async () => {
    const keys = (html: string) => {
      document.body.insertAdjacentHTML('beforeend', html)
      at('in').focus()
      const on = focusedBlock()
      document.querySelector('[data-hero-panel]')?.remove()
      return [
        on?.name,
        on &&
          blockKeys(on, true)
            .map(k => k.keys)
            .join(' '),
      ]
    }
    const spot = (inside: string) =>
      `<div role="dialog" data-hero-panel="spots"><div id="in" data-hero-stop tabindex="0">${inside}</div></div>`
    expect(keys(spot('<a href="#/x">x</a>'))).toEqual(['spots', '←↑↓→ ⏎ z ? esc'])
    expect(keys(spot('text'))).toEqual(['spots', '←↑↓→ z ? esc'])
    expect(
      keys('<div role="dialog" data-hero-panel="crew"><button id="in" data-crew-agent="b">b</button></div>'),
    ).toEqual(['crew', '←↑↓→ ⏎ space z ? esc'])

    const enter = () => {
      const on = focusedBlock()
      const hint = on && blockKeys(on, true).find(k => k.keys === '⏎')
      return hint && [hint.label, hint.tone]
    }
    document.body.insertAdjacentHTML('beforeend', spot('<a href="#/x">x</a>'))
    at('in').focus()
    expect(enter()).toEqual(['open', undefined])
    document.querySelector('[data-hero-panel]')?.remove()
    document.body.insertAdjacentHTML('beforeend', spot('<button>Update<span class="sr-only"> (no)</span></button>'))
    render(<Footer />)
    at('in').focus()
    expect(enter()).toEqual(['Update', undefined])
    const footer = () => screen.getByRole('contentinfo').textContent
    await waitFor(() => expect(footer()).toContain('⏎Update'))
    const button = at('in').querySelector('button')
    button?.setAttribute('data-armed', 'true')
    expect(enter()).toEqual(['Update', 'fail'])
    const tone = () => screen.getByRole('contentinfo').innerHTML.includes('t-fail')
    await waitFor(() => expect(tone()).toBe(true))
    button?.removeAttribute('data-armed')
    await waitFor(() => expect(tone()).toBe(false))
    button?.setAttribute('aria-disabled', 'true')
    expect(enter()).toBeUndefined()

    document.querySelector('[data-hero-panel]')?.remove()
    const face = '<button aria-label="planner"><svg><text>z</text><text>?</text></svg></button>'
    document.body.insertAdjacentHTML('beforeend', spot(face))
    at('in').focus()
    expect(enter()).toEqual(['planner', undefined])
    at('in').querySelector('button')?.setAttribute('data-face', 'true')
    expect(enter()).toEqual(['open', undefined])
  })

  it('tells a folded crew’s frame from an unfolded one', () => {
    const space = () => {
      const on = focusedBlock()
      const page = pageKeys(on, { more: false, to: '', onActs: vi.fn(), onUp: vi.fn() })
      return [on ? blockKeys(on, true) : [], page].map(keys => keys.find(k => k.keys === 'space')?.label)
    }
    frameBlock('crew')
    expect(space()).toEqual(['settings', 'settings'])
    document.querySelector('[data-page-block="crew"]')?.setAttribute('data-crew-folded', '')
    expect(space()).toEqual(['actions', 'actions'])
  })

  it('opens the hero’s actions on Space', () => {
    frameBlock('hero')
    expect(press('Space')).toBe(true)
    press('Space', { repeat: true })
    expect(onHero).toHaveBeenCalledOnce()
    frameBlock('crew')
    expect(press('Space')).toBe(false)
  })
})

describe('a page without a desk', () => {
  const row = (n: number) =>
    `<li><a data-list-row href="#/f/${n}">Finding ${n}</a><button data-page-act id="drop${n}">Drop</button></li>`
  const draw = (rows = 2) => {
    const list = Array.from({ length: rows }, (_, n) => row(n + 1)).join('')
    document.body.innerHTML = `<main><div data-sub-block="42">
      <div data-page-head id="head"><div data-key-acts><button data-page-act id="close">Close</button></div></div>
      <section data-block-root id="plan"><header><h2><button data-block-head id="fold" aria-expanded="false"><span>Plan</span></button></h2></header></section>
      <div data-sub-block="Findings" id="findings"><ul>${list}</ul>
        <span id="slot"><button data-page-act id="post" data-outward="Post for all?">Post</button></span>
        <button data-page-act id="edit" aria-disabled="true" title="Read only">Edit</button></div>
    </div></main>`
  }
  const HEAD_ACTS: ActList = [{ label: 'Copy link', onSelect: vi.fn() }]
  const menu = (all = false, onAll = vi.fn()) => {
    const { unmount } = render(
      <PageMenu acts={HEAD_ACTS} route={['reviews', '7']} all={all} onAll={onAll} onClose={() => unmount()} />,
    )
    return screen.getAllByRole('menuitem').map(el => el.textContent)
  }
  const key = (code: string, k: string) => fireEvent.keyDown(screen.getByRole('menu'), { key: k, code })
  const frameOn = (id: string) => {
    press('ArrowDown')
    while (focused() !== id && press('ArrowDown'));
    expect(focused()).toBe(id)
  }

  it('walks its head, sections and marked boxes, from the body too', () => {
    draw()
    const seen = ['ArrowDown', 'ArrowDown', 'ArrowRight', 'ArrowDown', 'ArrowDown'].map(
      code => (press(code), focused()),
    )
    expect(seen).toEqual(['head', 'plan', 'plan', 'findings', 'findings'])
    at('findings').blur()
    press('ArrowUp')
    expect(focused()).toBe('findings')
  })

  it('frames its first block once drawn, leaving a control its focus', async () => {
    const marks = () => [focused(), at('head').hasAttribute('data-lit')]
    document.body.innerHTML = '<main><div data-sub-block="42"><button id="own">b</button></div></main>'
    const stop = frameFirst()
    try {
      expect(document.activeElement).toBe(document.body)
      draw()
      await waitFor(() => expect(marks()).toEqual(['head', true]))
      draw()
      await waitFor(() => expect(marks()).toEqual(['head', false]))
      press('ArrowDown')
      expect(focused()).toBe('plan')
    } finally {
      stop()
    }
    at('close').focus()
    frameFirst()()
    expect(focused()).toBe('close')
  })

  it('flashes its first block only once it is drawn, past the wait for the block', () => {
    vi.useFakeTimers()
    draw()
    document.querySelector('main')?.insertAdjacentHTML('beforeend', '<div class="shimmer"></div>')
    const stop = frameFirst()
    try {
      vi.advanceTimersByTime(2_500)
      expect([focused(), at('head').hasAttribute('data-lit')]).toEqual(['head', false])
      document.querySelector('.shimmer')?.remove()
      vi.advanceTimersByTime(100)
      expect(at('head').hasAttribute('data-lit')).toBe(true)
    } finally {
      stop()
      vi.useRealTimers()
    }
  })

  it('walks a hero and the head it draws as one block', () => {
    draw()
    const hero = '<div data-page-block="hero" id="hero"><div data-hero></div></div>'
    at('head').insertAdjacentHTML('beforebegin', hero)
    document.querySelector('[data-hero]')?.append(at('head'))
    const seen = ['ArrowDown', 'ArrowDown', 'ArrowUp'].map(code => (press(code), focused()))
    expect(seen).toEqual(['hero', 'plan', 'hero'])
    at('close').focus()
    expect([upLevel(), focused()]).toEqual([true, 'hero'])
  })

  it('leaves an arrow to the page while the framed block runs past its edge', () => {
    draw()
    frameOn('plan')
    const box = (el: string, top: number, bottom: number) =>
      vi.spyOn(document.querySelector(el) ?? document.body, 'getBoundingClientRect').mockReturnValue({
        ...new DOMRect(0, top, 100, bottom - top).toJSON(),
        toJSON: () => '',
      })
    box('main', 0, 500)
    box('#plan', 100, 900)
    expect([press('ArrowDown'), focused()]).toEqual([false, 'plan'])
    box('#head', -440, -400)
    box('#plan', -400, 400)
    box('#findings', 400, 440)
    expect([press('ArrowDown'), focused()]).toEqual([true, 'findings'])
  })

  it('unfolds a Section on Enter, walks inside a block and has nothing above a frame', () => {
    draw()
    const fold = vi.fn()
    at('fold').addEventListener('click', fold)
    frameOn('plan')
    press('Enter')
    expect([fold.mock.calls.length, focused()]).toEqual([1, 'fold'])
    expect([upLevel(), focused(), upLevel()]).toEqual([true, 'plan', false])
    press('ArrowDown')
    press('Enter')
    expect(document.activeElement?.textContent).toBe('Finding 1')
    press('ArrowDown')
    expect(focused()).toBe('drop1')
    expect([press('Space'), onHero.mock.calls.length]).toEqual([false, 0])
    leaveField(at('drop1'))
    expect([focused(), press('Space'), onHero.mock.calls]).toEqual(['findings', true, [[false]]])
    press('Semicolon', { shiftKey: true })
    expect(onHero).toHaveBeenLastCalledWith(true)
  })

  const outwardCmd = (post: () => void, byKey = true) => {
    at('slot').innerHTML = ''
    render(
      <KeyOutward.Provider value={byKey}>
        <Cmd cmd="" local label="Post" outward="Post for all?" onPress={post} />
      </KeyOutward.Provider>,
      { container: at('slot') },
    )
    const button = at('slot').querySelector('button')
    if (!button) throw new Error('no button')
    return button
  }

  it('arms a focused outward button by key and sends on the second press', () => {
    draw()
    const post = vi.fn()
    const button = outwardCmd(post)
    const click = (detail: number) => (fireEvent.click(button, { detail }), post.mock.calls.length)
    button.focus()
    expect([click(0), click(0)]).toEqual([0, 1])
    expect(click(1)).toBe(2)
    expect(click(0)).toBe(2)
    fireEvent.blur(button)
    expect([click(0), click(1)]).toEqual([2, 3])
    cleanup()
    fireEvent.click(outwardCmd(post, false), { detail: 0 })
    expect(post).toHaveBeenCalledTimes(4)
  })

  it('arms an outward menu row by key and runs it on one mouse click', () => {
    const send = vi.fn()
    render(
      <KeyOutward.Provider value>
        <Menu items={[{ label: 'Mark ready', outward: 'Mark ready?', keepOpen: true, onSelect: send }]} />
      </KeyOutward.Provider>,
    )
    fireEvent.keyDown(screen.getByRole('button', { name: 'More' }), { key: 'Enter' })
    const click = (detail: number) => {
      fireEvent.click(screen.getByText('Mark ready'), { detail })
      return send.mock.calls.length
    }
    expect([click(0), click(0), click(1)]).toEqual([0, 1, 2])
  })

  it.each([
    ['label', (el: HTMLElement) => void (el.textContent = 'Ship')],
    ['confirm', (el: HTMLElement) => void (el.dataset.outward = 'Post for two?')],
  ])('presses nothing when the button changed its %s under its menu', async (_, change) => {
    draw()
    const post = vi.fn()
    at('post').addEventListener('click', post)
    frameOn('findings')
    menu()
    change(at('post'))
    key('Digit1', '1')
    key('Digit1', '1')
    expect(screen.queryByRole('menu')).toBeNull()
    await new Promise(requestAnimationFrame)
    expect(post).not.toHaveBeenCalled()
  })

  it('lets a held key press no control', () => {
    draw()
    document.body.insertAdjacentHTML('beforeend', '<button id="out">o</button><textarea id="note"></textarea>')
    const stop = guardHeldKeys()
    const down = (id: string, code: string, repeat = false) => fireEvent.keyDown(at(id), { code, repeat })
    const up = (id: string) => fireEvent.keyUp(at(id), { code: 'Space' })
    try {
      for (const id of ['close', 'out']) {
        expect([down(id, 'Space'), up(id), down(id, 'Enter')]).toEqual([true, true, true])
        expect([down(id, 'Space', true), down(id, 'Enter', true)]).toEqual([false, false])
      }
      expect([down('findings', 'Space'), up('close')]).toEqual([true, false])
      expect([down('note', 'Space', true), up('note')]).toEqual([true, true])
    } finally {
      stop()
    }
    expect(down('out', 'Enter', true)).toBe(true)
  })

  it('lets Space press no control', () => {
    draw()
    at('slot').innerHTML = ''
    const merge = vi.fn()
    render(<Menu items={[{ label: 'Merge', confirm: 'Merge it?', onSelect: merge }]} />, { container: at('slot') })
    at('findings').insertAdjacentHTML('beforeend', '<textarea id="note"></textarea><input type="checkbox" id="pick">')
    const more = screen.getByRole('button', { name: 'More' })
    const space = (el: Element) => [
      fireEvent.keyDown(el, { key: ' ', code: 'Space' }),
      fireEvent.keyUp(el, { key: ' ', code: 'Space' }),
    ]
    const acts = vi.fn()
    const stop = guardSpace(acts)
    try {
      expect([space(at('drop1')), space(more)]).toEqual([
        [false, false],
        [false, false],
      ])
      fireEvent.keyDown(more, { code: 'Space', repeat: true })
      expect([acts.mock.calls.length, screen.queryByRole('menu')]).toEqual([2, null])
      expect([space(at('note')), space(at('pick'))]).toEqual([
        [true, true],
        [false, false],
      ])
      const checked = () => document.querySelector<HTMLInputElement>('#pick')?.checked
      expect([checked(), acts.mock.calls.length]).toEqual([false, 3])
      expect([fireEvent.keyDown(at('pick'), { code: 'Enter' }), checked()]).toEqual([false, true])
      fireEvent.keyDown(more, { key: 'Enter', code: 'Enter' })
      const item = screen.getByText('Merge')
      expect(space(item)).toEqual([false, false])
      expect(item.getAttribute('aria-label')).toBeNull()
      document.body.insertAdjacentHTML('beforeend', '<div role="dialog"><button id="ok">OK</button></div>')
      expect(space(at('ok'))).toEqual([false, false])
      expect([acts.mock.calls.length, merge.mock.calls.length]).toEqual([3, 0])
      document.body.insertAdjacentHTML(
        'beforeend',
        '<div role="menu" id="launch"><input type="checkbox" id="repo"></div>',
      )
      at('launch').addEventListener('keydown', e => e.stopPropagation())
      const toggled = vi.fn()
      at('repo').addEventListener('change', toggled)
      expect([space(at('repo')), toggled.mock.calls.length]).toEqual([[false, false], 0])
      fireEvent.keyDown(at('repo'), { key: 'Enter', code: 'Enter' })
      expect(toggled).toHaveBeenCalledTimes(1)
    } finally {
      stop()
    }
  })

  it.each([
    ['Bridge', false, 0],
    ['Lookout', true, 1],
  ])('takes Space in a DeskMenu as Enter in Lookout only: %s', (_, panel, runs) => {
    const run = vi.fn()
    render(
      <PanelContext value={panel}>
        <DeskMenu title="K-1" items={[{ label: 'Ship', confirm: 'Ship it?', onSelect: run }]} onClose={vi.fn()} />
      </PanelContext>,
    )
    const space = () => fireEvent.keyDown(screen.getByRole('menu'), { key: ' ', code: 'Space' })
    expect([space(), space()]).toEqual([false, false])
    expect(run).toHaveBeenCalledTimes(runs)
  })

  it('lets a held key neither arm nor run a menu item, nor send a one-line field', () => {
    const merge = vi.fn()
    const send = vi.fn()
    render(
      <>
        <Menu items={[{ label: 'Merge', confirm: 'Merge it?', onSelect: merge }]} />
        <input aria-label="Reply" onKeyDown={send} />
      </>,
    )
    const field = screen.getByLabelText('Reply')
    fireEvent.keyDown(screen.getByRole('button', { name: 'More' }), { key: 'Enter', code: 'Enter' })
    const item = screen.getByText('Merge')
    const hold = () => {
      for (const [key, code] of [
        ['Enter', 'Enter'],
        [' ', 'Space'],
      ])
        fireEvent.keyDown(item, { key, code, repeat: true })
    }
    const stop = guardHeldKeys()
    try {
      hold()
      expect(item.getAttribute('aria-label')).toBeNull()
      fireEvent.keyDown(item, { key: 'Enter', code: 'Enter' })
      expect(item.getAttribute('aria-label')).toBe('Merge: Merge it?')
      hold()
      expect(merge).not.toHaveBeenCalled()
      fireEvent.keyDown(field, { key: 'Enter', code: 'Enter', repeat: true })
      expect(send).not.toHaveBeenCalled()
      fireEvent.keyDown(field, { key: 'Enter', code: 'Enter' })
      expect(send).toHaveBeenCalledOnce()
    } finally {
      stop()
    }
    hold()
    expect(merge).toHaveBeenCalledOnce()
  })

  it('steps on from a closed menu’s trigger with ↑↓ and opens it with Enter', () => {
    draw()
    at('slot').innerHTML = ''
    render(<Menu items={[{ label: 'Merge', onSelect: vi.fn() }]} />, { container: at('slot') })
    at('edit').insertAdjacentHTML('afterend', '<button id="last">Last</button>')
    const more = screen.getByRole('button', { name: 'More' })
    const from = (key: string) => {
      more.focus()
      const passed = fireEvent.keyDown(more, { key, code: key })
      return [passed, focused(), !!screen.queryByRole('menu')]
    }
    const stop = stepOverMenus()
    try {
      expect(from('ArrowDown')).toEqual([false, 'edit', false])
      expect(from('ArrowUp')).toEqual([false, 'drop2', false])
      at('edit').remove()
      at('last').remove()
      expect(from('ArrowDown')).toEqual([true, more.id, false])
      expect(from('Enter')[2]).toBe(true)
    } finally {
      stop()
    }
  })

  it('steps over a closed menu’s trigger on a desk in the hero only', () => {
    const block = (name: string) =>
      `<div data-page-block="${name}"><button id="${name}-more" aria-haspopup="menu">⋯</button><button id="${name}-next">n</button></div>`
    document.body.innerHTML = `${block('hero')}<div data-desk>${block('list')}${block('record')}</div>`
    vi.spyOn(at('hero-next'), 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 30, 20, 20))
    vi.spyOn(at('hero-more'), 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 20, 20))
    const stop = stepOverMenus()
    const down = (name: string) => {
      at(`${name}-more`).focus()
      const reached = vi.fn()
      at(`${name}-more`).addEventListener('keydown', reached)
      fireEvent.keyDown(at(`${name}-more`), { code: 'ArrowDown' })
      return [focused(), reached.mock.calls.length]
    }
    try {
      expect(['hero', 'list', 'record'].map(down)).toEqual([
        ['hero-next', 0],
        ['list-more', 1],
        ['record-more', 1],
      ])
    } finally {
      stop()
    }
  })

  it('has the framed block’s actions and the page’s under digits, the rest under All actions', async () => {
    draw()
    const post = vi.fn()
    outwardCmd(post)
    frameOn('findings')
    expect(menu()).toEqual([
      '1Post',
      '2EditRead only',
      '3Drop · Finding 1',
      '4Drop · Finding 2',
      '5Close',
      '6Copy link',
    ])
    key('Digit2', '2')
    key('Digit1', '1')
    expect(screen.getAllByRole('menuitem')[0].textContent).toContain('Post for all?')
    key('Digit1', '1')
    await waitFor(() => expect(post).toHaveBeenCalledOnce())

    cleanup()
    draw(12)
    frameOn('findings')
    const onAll = vi.fn()
    expect(menu(false, onAll)).toHaveLength(10)
    key('Semicolon', ':')
    expect(onAll).toHaveBeenCalledOnce()
    cleanup()
    expect(menu(true)).toHaveLength(16)
  })

  it('names a row’s action by the row’s marked part, path or link, without its age or a repeated word', () => {
    const path = 'a/'.repeat(30) + 'Makefile'
    const apply = (name: string) =>
      `<span data-act-row data-act-name="${name}"><button data-page-act>Apply</button></span>`
    document.body.innerHTML = `<main><div data-sub-block="Your move">${apply('Makefile')}${apply(path)}<ul>
      <li><a data-list-row href="#/p"><span data-act-name>retry</span><span>Retry it</span><time>6m</time></a><button data-page-act>Ship</button></li>
      <li><a data-list-row href="#/q"><span>notes</span><span>notes</span><time>6m</time></a><button data-page-act>Post</button></li></ul></div></main>`
    const labels = pageActs([], []).map(a => a.label)
    expect(labels).toEqual(['Apply · Makefile', `Apply · …${path.slice(-47)}`, 'Ship · retry', 'Post · notes'])
  })

  it('offers only Esc in the footer while a field has the focus', async () => {
    draw()
    at('findings').insertAdjacentHTML('beforeend', '<textarea id="note"></textarea><input type="checkbox" id="pick">')
    const button = outwardCmd(vi.fn())
    const hints = (on?: At) => pageKeys(on, { more: true, to: 'Reviews', onActs: vi.fn(), onUp: vi.fn() })
    const keys = () => hints(focusedBlock()).map(k => k.keys)
    at('note').focus()
    expect(keys()).toEqual(['esc'])
    leaveField(at('note'))
    expect(keys()).toEqual(['space', '←↑↓→', '⏎', ':', 'esc'])
    at('pick').focus()
    expect(keys()).toEqual(['space', '←↑↓→', '⏎', 'esc'])
    at('edit').focus()
    expect(keys()).toEqual(['space', '←↑↓→', ':', 'esc'])

    const Space = () => <output>{hints(useFocusedBlock()).find(k => k.keys === 'space')?.label}</output>
    render(<Space />)
    const says = (label: string) => waitFor(() => expect(screen.getByRole('status').textContent).toBe(label))
    for (const el of [button, at('pick'), at('edit')]) {
      el.focus()
      await says('actions')
    }
    button.focus()
    fireEvent.click(button)
    await says('actions')
  })

  it('keeps a typed reply over two Escapes', () => {
    document.body.innerHTML = ''
    const ask = { id: 9, item: 5, at: 5, question: 'Post?', options: [{ key: 'Post', label: 'post', action: 'post' }] }
    const output = { replies: [{ thread: 'd1', body: 'Capped.' }] }
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const part = {
      id: 5,
      kind: 'part',
      task: 'K-1',
      title: 'Part',
      state: 'asking',
      waiting: {},
      asks: [ask],
      steps: [{ id: 2, step: 'draft', ended: 4, output }],
      docs: { threads: { threads: [{ id: 'd1', question: true, note: 'Why?' }] } },
    } as unknown as ItemView
    const toDesk = vi.fn(() => cleanup())
    const idle = () => {}
    function Page() {
      useShortcuts({
        togglePalette: idle,
        clearFilter: () => false,
        focusFilter: idle,
        openPage: idle,
        toggleKeys: idle,
        back: idle,
        up: () => void (upLevel() || toDesk()),
        leaveField,
        keysOpen: false,
        enabled: true,
      })
      return <PartAskBlock part={part} detail={null} />
    }
    const open = () =>
      render(
        <BoardFixture.Provider value={testBoard()}>
          <Page />
        </BoardFixture.Provider>,
      )
    const reply = () => screen.getByLabelText<HTMLTextAreaElement>('Reply to #1')
    const note = () => screen.getByLabelText<HTMLTextAreaElement>(/questions$/)
    const escape = () => fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape', code: 'Escape' })
    open()
    fireEvent.change(note(), { target: { value: 'Ask her' } })
    fireEvent.change(reply(), { target: { value: 'Capped at 5.' } })
    reply().focus()
    escape()
    expect([focused(), toDesk.mock.calls.length]).toEqual(['part-move', 0])
    escape()
    expect([toDesk.mock.calls.length, screen.queryByLabelText('Reply to #1')]).toEqual([1, null])
    open()
    expect([reply().value, note().value]).toEqual(['Capped at 5.', 'Ask her'])
  })

  function Shortcuts() {
    const idle = () => {}
    useShortcuts({
      togglePalette: idle,
      clearFilter: () => false,
      focusFilter: idle,
      openPage: idle,
      toggleKeys: idle,
      back: idle,
      up: () => void upLevel(),
      leaveField,
      blockKey: e => blockKey(e, onHero),
      keysOpen: false,
      enabled: true,
    })
    return null
  }
  const arrow = (code: string) => {
    const passed = fireEvent.keyDown(document.activeElement ?? document.body, { code, key: code })
    return [passed, focused()]
  }

  it('takes the first row on Enter, past a search and a head', () => {
    draw()
    at('findings').insertAdjacentHTML('afterbegin', '<input id="find" data-page-search><button id="all">All</button>')
    frameOn('findings')
    press('Enter')
    expect(document.activeElement?.textContent).toBe('Finding 1')
  })

  it('leaves a field by an arrow only at its caret’s edge, a search by ↓ to a row', () => {
    draw()
    at('findings').insertAdjacentHTML('afterbegin', '<input id="find" data-page-search>')
    at('findings').insertAdjacentHTML(
      'beforeend',
      '<textarea id="note"></textarea><input type="number" id="count"><button id="after">a</button>',
    )
    render(<Shortcuts />)
    const note = document.querySelector('textarea')
    if (!note) throw new Error('no field')
    note.value = 'ab'
    const from = (id: string, code: string, caret?: number) => {
      at(id).focus()
      if (caret !== undefined) note.setSelectionRange(caret, caret)
      return arrow(code)
    }
    expect(from('note', 'ArrowDown', 1)).toEqual([true, 'note'])
    expect(from('note', 'ArrowUp', 1)).toEqual([true, 'note'])
    expect(from('note', 'ArrowDown', 2)).toEqual([false, 'count'])
    expect(from('note', 'ArrowUp', 0)).toEqual([false, 'edit'])
    expect(from('count', 'ArrowDown')).toEqual([true, 'count'])
    expect(from('find', 'ArrowDown')[0]).toBe(false)
    expect(document.activeElement?.textContent).toBe('Finding 1')
  })

  it('names in the footer what the keys do on a tab and on a block with nothing inside', async () => {
    document.body.innerHTML = '<main><div id="empty" data-sub-block="Empty">none</div><div id="strip"></div></main>'
    function Tabs() {
      const [tab, setTab] = useState('one')
      const tabs = ['one', 'two'].map(id => ({ id, label: id }))
      return (
        <PanelContext value={false}>
          <TabStrip tabs={tabs} value={tab} onChange={setTab} />
        </PanelContext>
      )
    }
    function Hints() {
      const on = useFocusedBlock()
      const keys = pageKeys(on, { more: false, to: '', onActs: vi.fn(), onUp: vi.fn() })
      return <output>{keys.map(k => k.keys).join(' ')}</output>
    }
    render(<Tabs />, { container: at('strip') })
    render(<Shortcuts />)
    render(<Hints />)
    const says = (keys: string) => waitFor(() => expect(screen.getByRole('status').textContent).toBe(keys))
    const tab = (name: string) => screen.getByRole('button', { name })

    act(() => tab('one').focus())
    await says('space ←→ ⏎ esc')
    expect(arrow('ArrowDown')[0]).toBe(true)
    expect(document.activeElement).toBe(tab('one'))
    fireEvent.keyDown(tab('one'), { key: 'ArrowRight', code: 'ArrowRight' })
    expect(document.activeElement).toBe(tab('two'))
    expect(tab('one').getAttribute('aria-current')).toBe('true')

    act(() => void upLevel())
    act(() => void press('ArrowUp'))
    expect(focused()).toBe('empty')
    await says('space ←↑↓→ esc')
    act(() => void press('Enter'))
    expect(focused()).toBe('empty')
    at('empty').insertAdjacentHTML('beforeend', '<button id="late">l</button>')
    await says('space ←↑↓→ ⏎ esc')
    act(() => void press('Enter'))
    expect(focused()).toBe('late')
  })

  it('names / in the footer once the page has a search', async () => {
    document.body.innerHTML = '<main><div data-sub-block="List" id="list">none</div></main><div id="foot"></div>'
    const idle = () => {}
    const walk = { on: false, n: 0 } as unknown as Walk // eslint-disable-line @typescript-eslint/consistent-type-assertions
    render(
      <PageFooter walk={walk} page="p" to="" acts={() => []} route={[]} onActs={idle} onUp={idle} onKeys={idle} />,
      { container: at('foot') },
    )
    const keys = () => [...at('foot').querySelectorAll('kbd')].map(k => k.textContent)
    await waitFor(() => expect(keys()).toContain('esc'))
    expect(keys()).not.toContain('/')
    at('list').insertAdjacentHTML('beforeend', '<input data-page-search>')
    await waitFor(() => expect(keys()).toContain('/'))
  })

  it('says under ? how to reach every action', () => {
    draw(12)
    const reach = (from?: At) => {
      const { container, unmount } = render(<PageKeys acts={() => HEAD_ACTS} route={['reviews', '7']} at={from} />)
      const texts = (tag: string) => [...container.querySelectorAll(tag)].map(el => el.textContent)
      const [keys, acts] = [texts('dt'), texts('dd')]
      unmount()
      expect([acts.length, keys.filter(k => !k)]).toEqual([16, []])
      return (act: string) => keys[acts.indexOf(act)]
    }
    const top = reach()
    expect([top('Close'), top('Copy link'), top('Post'), top('Drop · Finding 12')]).toEqual([
      'Space 1',
      'Space 2',
      'findingsSpace',
      ':',
    ])
    const inList = reach({ block: 'section', name: 'findings', framed: true })
    expect([inList('Post'), inList('Drop · Finding 1')]).toEqual(['Space 1', 'Space 3'])
  })
})

describe('the hero’s actions', () => {
  afterEach(() => history.replaceState(null, '', '/'))

  const pause = vi.fn()
  const config = vi.fn()
  const acts: ActList = [
    { label: 'Pause', button: <button aria-label="Pause intake" onClick={pause} /> },
    { label: 'Config', onSelect: config },
  ]
  const draw = () => {
    document.body.innerHTML = ''
    render(
      <LayoutContext.Provider value={{ kind: 'bridge' }}>
        <div data-page-block="hero">
          <Hero act={{ kind: 'alone' }} mascot={() => null} title="H" state="idle" tone="idle" actions={acts} />
        </div>
      </LayoutContext.Provider>,
    )
    render(<HeroMenu acts={acts} route={['tasks']} onClose={() => {}} />)
    return screen.getAllByRole('menuitem')
  }

  it('hold its title button and its ⋯, each run by its digit', () => {
    expect(draw()).toHaveLength(2)
    const menu = screen.getByRole('menu')
    fireEvent.keyDown(menu, { key: '1', code: 'Digit1' })
    fireEvent.keyDown(menu, { key: '2', code: 'Digit2' })
    expect([pause.mock.calls.length, config.mock.calls.length]).toEqual([1, 1])
  })

  it('keep their digits beside one with a letter of its own, which comes first', () => {
    const open = vi.fn()
    render(<HeroMenu acts={[...acts, { label: 'Open', letter: 'o', onSelect: open }]} route={[]} onClose={() => {}} />)
    pause.mockClear()
    config.mockClear()
    const menu = screen.getByRole('menu')
    expect(screen.getAllByRole('menuitem')[0].textContent).toContain('Open')
    fireEvent.keyDown(menu, { key: 'o', code: 'KeyO' })
    fireEvent.keyDown(menu, { key: '1', code: 'Digit1' })
    expect([open.mock.calls.length, config.mock.calls.length]).toEqual([1, 1])
  })

  it('run one with a confirm on the second press of its digit, never on a held one', () => {
    const restart = vi.fn()
    render(<HeroMenu acts={[{ label: 'Restart', confirm: 'Now?', onSelect: restart }]} route={[]} onClose={() => {}} />)
    const one = (repeat = false) => fireEvent.keyDown(screen.getByRole('menu'), { key: '1', code: 'Digit1', repeat })
    one()
    one(true)
    one(true)
    expect(restart).not.toHaveBeenCalled()
    one()
    expect(restart).toHaveBeenCalledOnce()
  })

  it('switch to Lookout in the Bridge tab', () => {
    history.replaceState(null, '', '/?in=cmux&bridge')
    const last = draw().at(-1)
    if (last) fireEvent.click(last)
    expect(runMock).toHaveBeenCalledWith('lookout', { route: 'tasks' })
  })
})
