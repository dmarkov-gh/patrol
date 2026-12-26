import { act, fireEvent, render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { PanelContext } from '../lib/route'
import { boardTarget, Cmd, type CommandCall } from './cmd'

const runMock = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), run: runMock }))

beforeEach(() => runMock.mockClear())

describe('boardTarget', () => {
  it('takes the first declared field and maps an MR URL to repo!n', () => {
    expect(boardTarget('ship', { id: 7, reviewer: 'x' })).toBe('7')
    expect(boardTarget('stage', { mr: 'https://x/g/pay/-/merge_requests/12' })).toBe('pay!12')
    expect(boardTarget('focus', { name: 'w-1' })).toBeNull()
  })
})

describe('Cmd', () => {
  it.each([
    [false, undefined, false, 'fail'],
    [false, undefined, true, 'you'],
    [true, undefined, true, 'you'],
    [false, 'done', false, 'done'],
    [true, 'done', false, 'done'],
    [false, 'work', false, 'work'],
    [false, 'you', false, 'you'],
    [false, 'fail', true, 'fail'],
  ] as const)(
    'arms a button in its tone, with the armed class in Bridge alone (panel %s, %s, safe %s)',
    (panel, tone, safe, armed) => {
      render(
        <PanelContext.Provider value={panel}>
          <Cmd cmd="" label="Land" confirm="Land it?" tone={tone} safe={safe} armed onPress={() => {}} />
        </PanelContext.Provider>,
      )
      const button = screen.getByRole('button')
      expect(button.classList.contains('armed')).toBe(!panel)
      expect(button.classList.contains('t-' + armed)).toBe(true)
      expect(button.dataset.armed).toBe(armed)
    },
  )

  it.each<CommandCall>([
    { cmd: 'focus', args: { name: 'w-1' } },
    { cmd: 'bridge', args: { route: '/tasks' } },
  ])('settles $cmd as soon as the request returns', async call => {
    render(<Cmd {...call} label="Go" />)
    const btn = screen.getByRole('button', { name: 'Go' })
    await act(async () => {
      fireEvent.click(btn)
    })
    expect(runMock).toHaveBeenCalledWith(call.cmd, call.args)
    expect(btn.getAttribute('aria-disabled')).toBeNull()
    expect(btn.querySelector('svg')).toBeNull()
  })

  it('keeps a command with a board row busy after the request returns', async () => {
    render(<Cmd cmd="stage" args={{ mr: 'https://x/-/merge_requests/1' }} label="Go" />)
    const btn = screen.getByRole('button', { name: 'Go' })
    await act(async () => {
      fireEvent.click(btn)
    })
    expect(btn.getAttribute('aria-disabled')).toBe('true')
  })

  it('releases the clicked key when args flip before the settle', async () => {
    vi.useFakeTimers()
    const flip = (state: 'on' | 'off') => <Cmd cmd="intake" args={{ leader: 'steward', state }} label="Go" />
    const view = render(flip('off'))
    const btn = screen.getByRole('button', { name: 'Go' })
    await act(async () => {
      fireEvent.click(btn)
    })
    view.rerender(flip('on'))
    await act(() => vi.runAllTimersAsync())
    view.rerender(flip('off'))
    expect(btn.getAttribute('aria-disabled')).toBeNull()
    await act(async () => {
      fireEvent.click(btn)
    })
    expect(runMock).toHaveBeenCalledTimes(2)
    vi.useRealTimers()
  })

  it('goes inert while the stream is lost and is active again with the next frame', async () => {
    class Source {
      static last: Source
      onmessage: ((ev: { data: string }) => void) | null = null
      onerror: (() => void) | null = null
      constructor() {
        Source.last = this
      }
      addEventListener() {}
      close() {}
    }
    vi.resetModules()
    vi.stubGlobal('EventSource', Source)
    const { createElement } = await import('react')
    const lib = await import('@testing-library/react')
    const { Cmd: Fresh } = await import('./cmd')
    const { testBoard } = await import('../fixtures/test-board')
    const press = vi.fn()
    lib.render(
      createElement(
        'div',
        null,
        createElement(Fresh, { cmd: 'focus', args: { name: 'w-1' }, label: 'Go' }),
        createElement(Fresh, { cmd: '', label: 'Close', onPress: press, local: true }),
      ),
    )
    const btn = lib.screen.getByRole('button', { name: 'Go' })
    const close = lib.screen.getByRole('button', { name: 'Close' })
    await lib.act(async () => Source.last.onmessage?.({ data: JSON.stringify(testBoard()) }))
    expect(btn.getAttribute('aria-disabled')).toBeNull()

    await lib.act(async () => Source.last.onerror?.())
    expect(btn.getAttribute('aria-disabled')).toBe('true')
    expect(btn.getAttribute('title')).toBe('patrol not answering')
    await lib.act(async () => {
      lib.fireEvent.click(btn)
    })
    expect(runMock).not.toHaveBeenCalled()
    expect(close.getAttribute('aria-disabled')).toBeNull()
    lib.fireEvent.click(close)
    expect(press).toHaveBeenCalledTimes(1)

    await lib.act(async () => Source.last.onmessage?.({ data: JSON.stringify(testBoard()) }))
    expect(btn.getAttribute('aria-disabled')).toBeNull()
    lib.cleanup()
    vi.unstubAllGlobals()
  })

  it.each([
    ['tailnet', null],
    ['passkey-add', 'Add a passkey to act from this phone.'],
  ])('on a %s phone a Mac-only command is inert, and a phone one has title %s', (state, read) => {
    const mac = 'Do this on the Mac'
    const meta = document.createElement('meta')
    meta.name = 'patrol-fixture'
    document.head.append(meta)
    history.replaceState(null, '', `/?state=${state}`)
    try {
      render(
        <>
          <Cmd cmd="remote-lan-on" label="On" />
          <Cmd cmd="seen" args={{ task: 'K-1', upto: 3 }} label="Seen" />
          <Cmd cmd="" label="Apply" onPress={() => {}} />
          <Cmd cmd="" label="Open" local onPress={() => {}} />
        </>,
      )
      const on = screen.getByRole('button', { name: /^On/ })
      const seen = screen.getByRole('button', { name: /^Seen/ })
      expect([on.getAttribute('aria-disabled'), on.getAttribute('title')]).toEqual(['true', mac])
      expect(seen.getAttribute('title')).toBe(read)
      expect(seen.getAttribute('aria-disabled')).toBe(read ? 'true' : null)
      const apply = screen.getByRole('button', { name: /^Apply/ })
      expect([apply.getAttribute('aria-disabled'), apply.getAttribute('title')]).toEqual([read ? 'true' : null, read])
      expect(screen.getByRole('button', { name: 'Open' }).getAttribute('aria-disabled')).toBeNull()
    } finally {
      meta.remove()
      history.replaceState(null, '', '/')
    }
  })
})
