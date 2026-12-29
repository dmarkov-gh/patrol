import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { BoardFixture } from '../lib/store'
import { dropLocks } from '../ui/held'
import { AgentAsk, bindLabel } from './agent-ask'

import type { StoredAsk } from '../api/area'
import type { Board } from '../lib/types'

const runMock = vi.hoisted(() => vi.fn(async (..._args: unknown[]) => true))
vi.mock('../lib/api', async orig => ({ ...(await orig<typeof import('../lib/api')>()), run: runMock }))
const watched = vi.hoisted((): { hear?: (b: Board) => void } => ({}))
vi.mock('../lib/store', async orig => ({
  ...(await orig<typeof import('../lib/store')>()),
  watchBoard: (l: (b: Board) => void) => {
    watched.hear = l
  },
}))

afterEach(() => {
  cleanup()
  runMock.mockClear()
  vi.useRealTimers()
  dropLocks('')
})

// eslint-disable-next-line @typescript-eslint/consistent-type-assertions
const boardWith = (commands: unknown[]) => ({ commands, features: [], state: 'running' }) as unknown as Board

describe('bindLabel', () => {
  it('shows the delay after the bind as its largest whole unit', () => {
    expect(bindLabel('after:land', '24h')).toBe('after land +1d')
    expect(bindLabel('after:reload', '1h')).toBe('after reload +1h')
    expect(bindLabel('after:land', '1h30m')).toBe('after land +90m')
    expect(bindLabel('after:land', '45s')).toBe('after land +45s')
  })

  it('shows the bind alone with no delay', () => {
    expect(bindLabel('after:land')).toBe('after land')
    expect(bindLabel('before:code', '')).toBe('before code')
    expect(bindLabel()).toBe('')
  })
})

describe('AgentAsk', () => {
  const ask = (over: Partial<StoredAsk> = {}): StoredAsk => ({
    id: 3,
    agent: 'steward',
    run: 0,
    item: 0,
    at: 1,
    text: 'Look at the page',
    command: 'open page',
    dir: '/r',
    state: 'open',
    answer: '',
    answered_at: 0,
    ...over,
  })

  it('shows what the agent tried under the command', () => {
    const { getByText } = render(<AgentAsk ask={ask({ tried: 'no access to the page' })} />)
    expect(getByText('Tried: no access to the page')).toBeTruthy()
  })

  it('shows no tried line for an ask without one', () => {
    const { queryByText } = render(<AgentAsk ask={ask()} />)
    expect(queryByText(/^Tried:/)).toBeNull()
  })

  it('shows the shots of an ask about the page as images', () => {
    const { getAllByAltText } = render(<AgentAsk ask={ask({ shots: 2 })} />)
    expect(getAllByAltText('Shot of the page').map(i => i.getAttribute('src'))).toEqual([
      '/patrol/api/delivery/3/file/1',
      '/patrol/api/delivery/3/file/2',
    ])
  })

  it('shows the url of an ask about the page as a link', () => {
    const { getByRole, queryByAltText } = render(<AgentAsk ask={ask({ url: 'http://localhost:5173/board' })} />)
    expect(getByRole('link').getAttribute('href')).toBe('http://localhost:5173/board')
    expect(queryByAltText('Shot of the page')).toBeNull()
  })

  it('links the live page of an issue’s ask, once, and none for an agent’s own', () => {
    const page = { state: 'up', url: 'http://[::1]:7363/patrol/' }
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    const board = {
      ...boardWith([]),
      steward: {
        issues: [
          { id: 9, flow: { live_page: page } },
          { id: 8, flow: {} },
        ],
      },
    } as unknown as Board
    const links = (item: number, inBlock?: boolean) => {
      cleanup()
      render(
        <BoardFixture value={board}>
          <AgentAsk ask={ask({ item })} inBlock={inBlock} />
        </BoardFixture>,
      )
      return screen.queryAllByRole('link', { name: 'Open live page' }).map(a => a.getAttribute('href'))
    }
    expect(links(9)).toEqual([page.url])
    expect(links(9, true)).toEqual([])
    expect(links(8)).toEqual([])
    expect(links(0)).toEqual([])
  })

  const blocked = () =>
    screen.getAllByRole('button', { name: /^(Done|Refuse|Send)/ }).map(b => b.getAttribute('aria-disabled'))

  it('blocks Done, Refuse and the reply from one press until it fails', async () => {
    vi.useFakeTimers()
    render(<AgentAsk ask={ask()} />)
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'later' } })
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    })
    await act(() => vi.advanceTimersByTimeAsync(5000))
    expect(blocked()).toEqual(['true', 'true', 'true'])
    fireEvent.click(screen.getByRole('button', { name: 'Refuse' }))
    fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })
    expect(runMock.mock.calls).toEqual([['area-ask', { id: 3, answer: 'done' }]])
  })

  it('frees the ask when the POST fails', async () => {
    runMock.mockResolvedValueOnce(false)
    render(<AgentAsk ask={ask()} />)
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    })
    expect(blocked().slice(0, 2)).toEqual([null, null])
  })

  it('frees the ask on a new failed area-ask row', async () => {
    const old = { cmd: 'area-ask', target: '', state: 'failed', ts: 1 }
    const view = (commands: unknown[]) => (
      <BoardFixture value={boardWith(commands)}>
        <AgentAsk ask={ask()} />
      </BoardFixture>
    )
    const { rerender } = render(view([old]))
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    })
    expect(blocked().slice(0, 2)).toEqual(['true', 'true'])
    rerender(view([{ ...old, ts: 2 }]))
    expect(blocked().slice(0, 2)).toEqual([null, null])
  })

  it('keeps the buttons and the sent reply held across a remount', async () => {
    const first = render(<AgentAsk ask={ask()} />)
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'later' } })
    await act(async () => {
      fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })
    })
    first.unmount()
    render(<AgentAsk ask={ask()} />)
    expect(blocked()).toEqual(['true', 'true', 'true'])
    expect(screen.getByRole<HTMLInputElement>('textbox').value).toBe('later')
    fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    expect(runMock).toHaveBeenCalledTimes(1)
  })

  const failedRow = { cmd: 'area-ask', target: '', state: 'failed', ts: 2 }

  it('frees a closed ask whose failed row the board has since dropped', async () => {
    const first = render(<AgentAsk ask={ask()} />)
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'later' } })
    await act(async () => {
      fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })
    })
    first.unmount()
    act(() => {
      watched.hear?.(boardWith([failedRow]))
      watched.hear?.(boardWith([]))
    })
    render(<AgentAsk ask={ask()} />)
    expect(blocked().slice(0, 2)).toEqual([null, null])
    expect(screen.getByRole<HTMLInputElement>('textbox').value).toBe('later')
    localStorage.clear()
  })

  it('frees only the ask answered last on the row all area asks share', async () => {
    render(
      <>
        <AgentAsk ask={ask()} />
        <AgentAsk ask={ask({ id: 4 })} />
      </>,
    )
    const done = () => screen.getAllByRole('button', { name: 'Done' })
    for (const button of done()) {
      await act(async () => {
        fireEvent.click(button)
      })
    }
    act(() => watched.hear?.(boardWith([failedRow])))
    act(() => watched.hear?.(boardWith([failedRow])))
    expect(done().map(b => b.getAttribute('aria-disabled'))).toEqual(['true', null])
  })

  it.each([
    ['before', false],
    ['after', true],
  ])('puts the reply back when its command fails %s the ok POST', async (_, posted) => {
    let land = (_ok: boolean) => {}
    runMock.mockImplementationOnce(() => new Promise<boolean>(r => (land = r)))
    const view = (commands: unknown[]) => (
      <BoardFixture value={boardWith(commands)}>
        <AgentAsk ask={ask()} />
      </BoardFixture>
    )
    const { rerender } = render(view([]))
    const field = () => screen.getByRole<HTMLInputElement>('textbox')
    fireEvent.change(field(), { target: { value: 'later' } })
    fireEvent.keyDown(field(), { key: 'Enter' })
    if (posted) await act(async () => land(true))
    rerender(view([{ cmd: 'area-ask', target: '', state: 'failed', ts: 2 }]))
    if (!posted) await act(async () => land(true))
    expect(field().value).toBe('later')
    expect(field().readOnly).toBe(false)
    localStorage.clear()
  })

  describe('approval form', () => {
    const open = () => render(<AgentAsk ask={ask({ item: 12, bind: 'before:code', command: '' })} approval />)
    const button = (name: string) => screen.getByRole('button', { name: new RegExp('^' + name) })

    it.each([
      ['Approve', '', { id: 3, answer: 'done' }],
      ['Rework', 'split it', { id: 3, answer: 'reply', text: 'split it' }],
      ['Wontfix', 'not worth it', { id: 3, answer: 'refused', text: 'not worth it' }],
    ])('posts %s', async (name, text, args) => {
      open()
      if (text) fireEvent.change(screen.getByRole('textbox'), { target: { value: text } })
      await act(async () => {
        fireEvent.click(button(name))
      })
      expect(runMock.mock.calls).toEqual([['area-ask', args]])
      localStorage.clear()
    })

    it('sends Rework on Enter', async () => {
      open()
      fireEvent.change(screen.getByRole('textbox'), { target: { value: 'split it' } })
      await act(async () => {
        fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })
      })
      expect(runMock.mock.calls).toEqual([['area-ask', { id: 3, answer: 'reply', text: 'split it' }]])
      localStorage.clear()
    })

    it('keeps Rework and Wontfix inert while the text is empty, with no Done, Refuse or Send', () => {
      open()
      for (const name of ['Rework', 'Wontfix']) {
        expect(button(name).getAttribute('aria-disabled')).toBe('true')
        fireEvent.click(button(name))
      }
      fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })
      expect(runMock).not.toHaveBeenCalled()
      expect(screen.queryByRole('button', { name: /^(Done|Refuse|Send)/ })).toBeNull()
    })
  })

  describe('decision form', () => {
    const open = () =>
      render(
        <AgentAsk
          ask={ask({
            command: '',
            url: 'http://localhost:5173/board',
            options: [
              { key: 'keep', label: 'Keep the columns' },
              { key: 'drop', label: 'Drop them' },
            ],
            pick: 'drop',
          })}
        />,
      )
    const buttons = () => screen.getAllByRole('button')
    const type = (value: string) => fireEvent.change(screen.getByRole('textbox'), { target: { value } })

    it('draws a button per option with the pick marked, the link and no Done', () => {
      open()
      expect(
        buttons()
          .slice(0, 3)
          .map(b => b.textContent),
      ).toEqual(['Keep the columns', 'Drop themagent’s pick', 'Refuse'])
      expect(screen.getByRole('link').getAttribute('href')).toBe('http://localhost:5173/board')
      expect(screen.queryByRole('button', { name: 'Done' })).toBeNull()
    })

    it.each([
      [0, '', { id: 3, answer: 'option', option: 'keep' }],
      [1, 'but not the ids', { id: 3, answer: 'option', option: 'drop', text: 'but not the ids' }],
      [2, 'later', { id: 3, answer: 'refused', text: 'later' }],
    ])('posts button %i with the typed text and blocks every control', async (n, text, args) => {
      open()
      if (text) type(text)
      await act(async () => {
        fireEvent.click(buttons()[n])
      })
      expect(buttons().map(b => b.getAttribute('aria-disabled'))).toEqual(['true', 'true', 'true', 'true'])
      buttons().forEach(b => fireEvent.click(b))
      expect(runMock.mock.calls).toEqual([['area-ask', args]])
      localStorage.clear()
    })

    it('sends the free reply on Enter, not the first option', async () => {
      open()
      type('neither')
      await act(async () => {
        fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })
      })
      expect(runMock.mock.calls).toEqual([['area-ask', { id: 3, answer: 'reply', text: 'neither' }]])
      localStorage.clear()
    })
  })

  it.each([
    ['an agent ask', {}],
    ['an issue ask', { item: 12, bind: 'after:land' }],
  ])('shows the reply field after Done and Refuse and no Reply… for %s', (_, over) => {
    const { getByRole, queryByText } = render(<AgentAsk ask={ask(over)} />)
    const done = getByRole('button', { name: 'Done' })
    const refuse = getByRole('button', { name: 'Refuse' })
    const field = getByRole('textbox', { name: 'Reply to ask 3' })
    expect(done.compareDocumentPosition(field) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(refuse.compareDocumentPosition(field) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(queryByText('Reply…')).toBeNull()
  })
})
