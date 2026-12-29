import type { ComponentProps } from 'react'

import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'

import { holdFocus } from '../app/focus-hold'
import { testBoard } from '../fixtures/test-board'
import { stubLayout } from '../fixtures/test-layout'
import { forgetPicks } from '../lib/desk-picks'
import { PanelContext, useRoute } from '../lib/route'
import { BoardFixture, FeatureSurface } from '../lib/store'
import { KeyOutward } from '../ui/cmd'
import { KIT_TASK, kitTaskBoard, kitTaskData } from './kit/task-fixtures'
import { TaskColumns } from './task-columns'
import { TaskFixture } from './task/shared'

const getTask = vi.hoisted(() => vi.fn())
const run = vi.hoisted(() => vi.fn(async () => true))
const shipPart = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../lib/api', async orig => ({
  ...(await orig<typeof import('../lib/api')>()),
  run,
  shipPart,
  getTask,
  getDiff: () => new Promise(() => {}),
  getJournal: () => Promise.resolve([]),
  getIssueBanter: () => Promise.resolve({ entries: [], total: 0, window: 20 }),
}))
// The store's link is lost from import: 30 s later `gone` drops the desk keys.
vi.mock('../lib/store', async orig => {
  const real = await orig<typeof import('../lib/store')>()
  return { ...real, useHealth: () => ({ ...real.useHealth(), gone: false }) }
})

const BASE = '#/task/' + KIT_TASK
const PICTURES = BASE + '/part/310'
const GATE = BASE + '/part/311'

type Kit = Parameters<typeof kitTaskData>[0]
type Data = ComponentProps<typeof TaskFixture.Provider>['value']

const withLoose = (fixture: Kit) => {
  const data = kitTaskData(fixture)
  data.detail?.trees.push({ dir: '/repos/tools', branch: KIT_TASK + '-tools', adds: 1, dels: 0 })
  return data
}

type PageProps = { b?: ReturnType<typeof kitTaskBoard>; data: Data; route?: string[] }

function Page({ b = kitTaskBoard('default'), data, route }: PageProps) {
  const here = useRoute().slice(1)
  return (
    <PanelContext.Provider value={false}>
      <KeyOutward.Provider value>
        <BoardFixture.Provider value={b}>
          <TaskFixture.Provider value={data}>
            <TaskColumns route={route ?? here} />
          </TaskFixture.Provider>
        </BoardFixture.Provider>
      </KeyOutward.Provider>
    </PanelContext.Provider>
  )
}

const go = (path: string) => history.replaceState(null, '', '/' + path)
const open = (path: string, fixture: Kit = 'default', data: Data = kitTaskData(fixture)) => {
  go(path)
  return render(<Page b={kitTaskBoard(fixture)} data={data} />)
}

const observer = globalThis.ResizeObserver

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', observer)
  localStorage.clear()
  sessionStorage.clear()
  forgetPicks()
  run.mockClear()
  shipPart.mockClear()
  getTask.mockReset()
  getTask.mockImplementation(() => new Promise(() => {}))
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  go('')
})

const names = () => [...document.querySelectorAll('[data-column]')].map(x => x.getAttribute('data-column'))
const spines = () => [...document.querySelectorAll('[data-spine]')].map(x => x.getAttribute('data-spine'))
const picked = () => document.querySelector('[data-column-row][aria-current]')?.getAttribute('data-column-row')
const focused = () => document.activeElement?.getAttribute('data-column-row')
const rowKeys = () =>
  [...document.querySelectorAll('[data-column-row]')].map(x => x.getAttribute('data-column-row') ?? '')
const pane = () => document.querySelector<HTMLElement>('[data-desk-detail]') ?? document.body
function press(code: string, key = code) {
  const el = document.activeElement ?? document.body
  // The browser clicks a link or a button on an Enter the page leaves to it.
  if (fireEvent.keyDown(el, { code, key }) && code === 'Enter') fireEvent.click(el, { detail: 0 })
}
function walkTo(key: string) {
  for (let n = 0; n < 20 && focused() !== key; n++) press('ArrowDown')
  expect(focused()).toBe(key)
}
const footer = () => screen.getByRole('contentinfo').textContent ?? ''

describe('TaskColumns', () => {
  it('goes from the task to a part, its diff and back by the keys, naming both at each step', async () => {
    open(BASE)
    await waitFor(() => expect(focused()).toBe('now'))
    walkTo('part:310')
    expect(location.hash).toBe(BASE)
    expect(footer()).toMatch(/⏎ ?pictures.*esc ?Tasks/)
    press('ArrowRight')
    expect(location.hash).toBe(BASE)
    press('Enter')
    expect(location.hash).toBe(PICTURES)
    const diff = () => document.activeElement?.hasAttribute('data-diff-open')
    await waitFor(() => expect(diff()).toBe(true))
    await waitFor(() => expect(footer()).toMatch(new RegExp(`⏎ ?Diff.*esc ?${KIT_TASK}`)))
    press('Enter')
    expect(location.hash).toBe(PICTURES + '/diff')
    await waitFor(() => expect(names()).toEqual(['diff']))
    expect(spines()).toEqual(['Tasks', KIT_TASK, 'pictures'])
    await waitFor(() => expect(document.activeElement?.hasAttribute('data-diff-head')).toBe(true))
    await waitFor(() => expect(footer()).toMatch(/⏎ ?(un)?fold .*, \. ?file.*esc ?pictures/))
    press('Escape')
    expect(location.hash).toBe(PICTURES)
    await waitFor(() => expect(diff()).toBe(true))
    press('Escape')
    expect(location.hash).toBe(BASE)
    await waitFor(() => expect(focused()).toBe('part:310'))
    press('KeyD', 'd')
    expect(location.hash).toBe(PICTURES + '/diff')
  })

  it('opens activity and now by `v` and `w` from the part and its diff', async () => {
    for (const from of [PICTURES, PICTURES + '/diff'])
      for (const [code, key, to] of [
        ['KeyV', 'v', BASE + '/activity'],
        ['KeyW', 'w', BASE + '/now'],
      ]) {
        open(from)
        await waitFor(() => expect(pane().contains(document.activeElement)).toBe(true))
        press(code, key)
        expect(location.hash).toBe(to)
        cleanup()
      }
  })

  it('x stops the task on the second press and esc drops the wait', async () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Macintosh')
    open(BASE)
    await waitFor(() => expect(focused()).toBe('now'))
    const button = screen.getByRole('button', { name: 'Stop' })
    expect(button.querySelector('[data-cap]')?.textContent).toBe('x')
    press('KeyX', 'x')
    expect(run).not.toHaveBeenCalled()
    press('Escape')
    expect(location.hash).toBe(BASE)
    press('KeyX', 'x')
    expect(run).not.toHaveBeenCalled()
    for (const path of [BASE, PICTURES + '/diff']) {
      cleanup()
      run.mockClear()
      open(path)
      await waitFor(() => expect(pane().contains(document.activeElement) || focused() === 'now').toBe(true))
      press('KeyX', 'x')
      expect(run).not.toHaveBeenCalled()
      press('KeyX', 'x')
      expect(run).toHaveBeenCalledExactlyOnceWith('stop', { task: KIT_TASK })
    }
  })

  it('x answers why the task’s Stop is held and arms nothing while the feature is not live', async () => {
    const b = kitTaskBoard('default')
    const features = [{ name: 'tasks', live: false, ready: false, off_by: 'page' }]
    for (const path of [BASE, PICTURES + '/diff']) {
      go(path)
      render(
        <FeatureSurface.Provider value="tasks">
          <Page b={{ ...b, features }} data={kitTaskData('default')} />
        </FeatureSurface.Provider>,
      )
      await waitFor(() => expect(pane().contains(document.activeElement) || focused() === 'now').toBe(true))
      press('KeyX', 'x')
      press('KeyX', 'x')
      expect(footer()).toContain('turned off by you')
      expect(footer()).not.toMatch(/again/)
      expect(run).not.toHaveBeenCalled()
      cleanup()
    }
  })

  it.each([
    ['', [KIT_TASK, 'now'], 'now'],
    ['/now', [KIT_TASK, 'now'], 'now'],
    ['/part/311', [KIT_TASK, 'gate'], 'part:311'],
    ['/part/313', [KIT_TASK, 'docs'], 'part:313'],
    ['/part/311/diff', ['diff'], undefined],
    ['/activity', [KIT_TASK, 'activity'], 'activity'],
    ['/files/task.md', [KIT_TASK, 'files'], 'files'],
  ])('opens the depth %s names', async (path, columns, row) => {
    open(BASE + path)
    await waitFor(() => expect(names()).toEqual(columns))
    expect(picked()).toBe(row)
    expect(location.hash).toBe(BASE + path)
  })

  it('shows a worktree without a part as a row and its diff alone', async () => {
    open(BASE, 'default', withLoose('default'))
    const loose = () => rowKeys().filter(k => k.startsWith('changes:'))
    await waitFor(() => expect(loose()).toEqual([expect.stringContaining(KIT_TASK + '-tools')]))
    walkTo(loose()[0])
    press('Enter')
    await waitFor(() => expect(names()).toEqual(['diff']))
    expect(location.hash).toContain(BASE + '/changes/')
  })

  it.each([
    [BASE + '/overview', BASE + '/activity'],
    [BASE + '/docs', BASE + '/files'],
    [BASE + '/parts', BASE],
    [BASE + '/changes', PICTURES + '/diff'],
    [BASE + '/diff', PICTURES + '/diff'],
    [PICTURES + '#part-diff', PICTURES + '/diff'],
    [BASE + '#t-chains', BASE + '/now#t-chains'],
    [BASE + '#event-2', BASE + '/activity#event-2'],
    [PICTURES + '#part-move', PICTURES + '#part-move'],
  ])('leads the old address %s to its column', async (from, to) => {
    open(from)
    await waitFor(() => expect(location.hash).toBe(to))
    await waitFor(() => expect(names().length).toBeGreaterThan(0))
  })

  it.each([
    ['#task-move', BASE + '/now'],
    ['/part/310#part-diff', PICTURES + '/diff'],
  ])('leads from another task’s address to this one’s %s', async (link, to) => {
    go('#/task/DEMO-102')
    const data = kitTaskData('default')
    const view = render(<Page data={data} route={['DEMO-102']} />)
    // The browser draws the new anchor before the page around the columns has the new route, all within a frame.
    const frame = vi.spyOn(globalThis, 'requestAnimationFrame').mockReturnValue(0)
    await act(async () => {
      const changed = new Promise(r => addEventListener('hashchange', r, { once: true }))
      location.hash = BASE + link
      await changed
    })
    expect(location.hash).toBe(BASE + link)
    frame.mockRestore()
    view.rerender(<Page data={data} />)
    // The your-move block drops its anchor once it is shown.
    await waitFor(() => expect(location.hash.replace('#task-move', '')).toBe(to))
  })

  it('leads a claimed worktree’s old address to its part’s diff', async () => {
    open(PICTURES)
    const tree = await waitFor(() => {
      const el = document.querySelector('[data-diff-open]')
      if (!el) throw new Error('no Diff yet')
      return el.getAttribute('data-diff-open') ?? ''
    })
    cleanup()
    open(`${BASE}/changes/${encodeURIComponent(tree)}`)
    await waitFor(() => expect(location.hash).toBe(PICTURES + '/diff'))
  })

  it('enters a part that asks at its action, which runs on the second Enter', async () => {
    open(GATE)
    await waitFor(() => expect(pane().contains(document.activeElement)).toBe(true))
    await waitFor(() => expect(document.activeElement?.textContent).toMatch(/Ship/))
    press('Enter')
    await waitFor(() => expect(footer()).toMatch(/again: /))
    press('Escape')
    expect(location.hash).toBe(GATE)
    press('Enter')
    expect(shipPart).not.toHaveBeenCalled()
    press('Enter')
    await waitFor(() => expect(shipPart).toHaveBeenCalledTimes(1))
  })

  it('counts what waits and asks each question once', async () => {
    open(BASE, 'waiting')
    const line = await waitFor(() => {
      const el = document.querySelector('[data-column-row="now"]')
      if (!el) throw new Error('no now row')
      return el
    })
    expect(line.textContent).toMatch(/\d+ wait for you/)
    expect(screen.getAllByText('Tag now, or wait for the lesson?')).toHaveLength(1)
    for (const id of ['task-move', 't-next', 't-chains']) expect(document.querySelectorAll('#' + id).length, id).toBe(1)
  })

  it('counts a design only while its question is drawn, and a release ready for prod', async () => {
    const { design } = kitTaskData('waiting').detail ?? {}
    const count = async (call: string, prod = '') => {
      const data = kitTaskData('default')
      if (data.detail) Object.assign(data.detail, { stage: 'design', design, call })
      const b = kitTaskBoard('default')
      go(BASE)
      render(<Page b={{ ...b, releases: b.releases.map(r => ({ ...r, key: KIT_TASK, prod })) }} data={data} />)
      await waitFor(() => expect(focused()).toBe('now'))
      const n = parseInt(/(\d+) waits? for you/.exec(document.activeElement?.textContent ?? '')?.[1] ?? '0')
      cleanup()
      return n
    }
    const runs = await count('running')
    expect(await count('')).toBe(runs + 1)
    expect(await count('running', 'manual')).toBe(runs + 1)
  })

  it('folds the done parts and keeps the opened one', async () => {
    open(BASE)
    await waitFor(() => expect(rowKeys()).toContain('done'))
    expect(rowKeys()).not.toContain('part:313')
    walkTo('done')
    press('Enter')
    await waitFor(() => expect(rowKeys()).toContain('part:313'))
    expect(location.hash).toBe(BASE)
    press('Enter')
    await waitFor(() => expect(rowKeys()).not.toContain('part:313'))
  })

  it.each([
    ['now', BASE + '/now', 'waiting'],
    ['a part that asks', GATE, 'default'],
    ['a part with threads to post', PICTURES, 'waiting'],
    ['the files', BASE + '/files', 'waiting'],
  ] as const)('reaches every link and button of %s', async (_, path, fixture) => {
    onTestFinished(stubLayout())
    open(path, fixture)
    await waitFor(() => expect(pane().contains(document.activeElement)).toBe(true))
    await act(async () => {})
    const seen = new Set<Element | null>([document.activeElement])
    for (const code of ['ArrowUp', 'ArrowDown'])
      for (let n = 0; n < 200; n++) {
        const from = document.activeElement
        press(code)
        if (document.activeElement === from) break
        seen.add(document.activeElement)
      }
    const targets = [...pane().querySelectorAll('a[href], button:not(:disabled), summary')]
    expect(targets.length).toBeGreaterThan(0)
    expect(targets.filter(el => !seen.has(el)).map(el => el.outerHTML.slice(0, 120))).toEqual([])
  })

  it('opens the part’s actions and the task’s on Space', async () => {
    open(BASE)
    await waitFor(() => expect(focused()).toBe('now'))
    walkTo('part:310')
    press('Space', ' ')
    const menu = within(await screen.findByRole('menu'))
    expect(menu.getByText('Stop')).toBeTruthy()
    for (const act of ['Stop ' + KIT_TASK, 'Research chat']) expect(menu.getByText(act)).toBeTruthy()
    fireEvent.click(menu.getByText('Stop'))
    await waitFor(() => expect(location.hash).toBe(PICTURES))
    expect(await screen.findByLabelText('Comment to stop')).toBeTruthy()
    expect(run).not.toHaveBeenCalled()
  })

  it('names the task’s Stop by its key and no diff at a part with neither a step nor a worktree', async () => {
    open(BASE + '/part/312')
    await waitFor(() => expect(footer()).toMatch(/actions/))
    expect(footer()).not.toMatch(/diff/i)
    press('Space', ' ')
    const menu = within(await screen.findByRole('menu'))
    expect(menu.getByText('Stop ' + KIT_TASK)).toBeTruthy()
    expect(menu.queryByText('Stop')).toBeNull()
  })

  it('closes a step form left behind, so the arrows and Esc keep their place', async () => {
    onTestFinished(stubLayout())
    open(BASE)
    await waitFor(() => expect(focused()).toBe('now'))
    walkTo('part:310')
    const stop = async () => {
      press('Space', ' ')
      fireEvent.click(within(await screen.findByRole('menu')).getByText('Stop'))
      const field = await screen.findByLabelText('Comment to stop')
      await waitFor(() => expect(location.hash).toBe(PICTURES))
      await waitFor(() => expect(document.activeElement).toBe(field))
      pane().focus()
    }
    await stop()
    press('Escape')
    await waitFor(() => expect(focused()).toBe('part:310'))
    press('ArrowDown')
    await waitFor(() => expect(focused()).not.toBe('part:310'))
    press('ArrowUp')
    await waitFor(() => expect(focused()).toBe('part:310'))
    await act(async () => {})
    expect(location.hash).toBe(BASE)
    expect(focused()).toBe('part:310')
    await stop()
    press('KeyD', 'd')
    await waitFor(() => expect(names()).toEqual(['diff']))
    press('Escape')
    await waitFor(() => expect(document.activeElement?.hasAttribute('data-diff-open')).toBe(true))
    expect(screen.queryByLabelText('Comment to stop')).toBeNull()
  })

  it('keeps the arrows on the record’s rows after Esc closes a step form', async () => {
    onTestFinished(stubLayout())
    onTestFinished(holdFocus())
    open(BASE)
    await waitFor(() => expect(focused()).toBe('now'))
    walkTo('part:310')
    press('Space', ' ')
    fireEvent.click(within(await screen.findByRole('menu')).getByText('Stop'))
    const field = await screen.findByLabelText('Comment to stop')
    await waitFor(() => expect(document.activeElement).toBe(field))
    press('Escape')
    await waitFor(() => expect(document.activeElement).toBe(pane()))
    press('ArrowDown')
    expect(document.activeElement).not.toBe(pane())
    expect(pane().contains(document.activeElement)).toBe(true)
  })

  it('says so of a part the task has not, and not while it loads', async () => {
    open(BASE + '/part/999', 'default', { ...kitTaskData('default'), detail: null })
    await waitFor(() => expect(names()).toEqual([KIT_TASK, 'part']))
    expect(screen.queryByText(/^No part/)).toBeNull()
    cleanup()
    open(BASE + '/part/999')
    expect(await screen.findByText(`No part #999 in ${KIT_TASK}.`)).toBeTruthy()
  })

  it.each([
    [undefined, 'No such task.'],
    ['bad key "x"', 'No such task.'],
    ['Bad Gateway', 'Bad Gateway'],
  ])('tells a missing task from a failed read: %s', async (error, text) => {
    if (error) getTask.mockRejectedValue(new Error(error))
    else getTask.mockResolvedValue({ key: 'DEMO-9', card: '', files: [], journal: null, trees: [] })
    go('#/task/DEMO-9')
    render(<Page b={testBoard()} data={null} />)
    expect(await screen.findByText(new RegExp(text))).toBeTruthy()
    expect(!!screen.queryByRole('button', { name: 'Retry' })).toBe(text !== 'No such task.')
  })
})
