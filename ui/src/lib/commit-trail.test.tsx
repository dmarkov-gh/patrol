// @vitest-environment node
// testing-library evaluates react-dom in the jsdom environment before a test can install the hook.
// @ts-expect-error -- the UI has no @types/node
import { setImmediate } from 'node:timers/promises'
import { memo, useLayoutEffect, useSyncExternalStore } from 'react'
import { expect, it, onTestFinished, vi } from 'vitest'

import { commitStats, commitTrail, installCommitTrail, PageSection } from './commit-trail'
import { reportOnce } from './page-errors'

const reportPageError = vi.hoisted(() => vi.fn<(message: string, detail: string) => void>())
vi.mock('./api', () => ({ reportPageError }))

async function stubDom() {
  // @ts-expect-error jsdom ships no types
  const { JSDOM } = await import('jsdom')
  const { window } = new JSDOM('<div id="root"></div>', { url: 'http://localhost/#/tasks' })
  vi.stubGlobal('window', window)
  vi.stubGlobal('document', window.document)
  vi.stubGlobal('location', window.location)
}

function Child({ n }: { n: number }) {
  return <i>{n}</i>
}

let count = 0
const listeners = new Set<() => void>()
const subscribe = (l: () => void) => {
  listeners.add(l)
  return () => listeners.delete(l)
}
const bump = () => {
  count++
  listeners.forEach(l => l())
}

// Moves its store on every commit.
function Looper() {
  const n = useSyncExternalStore(subscribe, () => count)
  useLayoutEffect(bump)
  return (
    <>
      <Child n={n} />
      <Child n={-n} />
    </>
  )
}

const Idle = memo(function Idle() {
  return <b />
})

function Shell() {
  return (
    <>
      <Looper />
      <Idle />
    </>
  )
}

it('counts commits a minute', async () => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-01-01T00:00:00Z'))
  vi.resetModules()
  globalThis.__REACT_DEVTOOLS_GLOBAL_HOOK__ = undefined
  onTestFinished(() => {
    vi.useRealTimers()
    globalThis.__REACT_DEVTOOLS_GLOBAL_HOOK__ = undefined
  })
  const trail = await import('./commit-trail')
  trail.installCommitTrail()
  // A root without `current` makes the walk throw: the commit still counts.
  const commit = (n: number) => {
    const hook = globalThis.__REACT_DEVTOOLS_GLOBAL_HOOK__
    if (!hook?.onCommitFiberRoot) throw new Error('no commit hook')
    for (let i = 0; i < n; i++) Reflect.apply(hook.onCommitFiberRoot, hook, [1, {}])
  }
  commit(7)
  expect(trail.commitStats().perMin).toBe(7)

  vi.advanceTimersByTime(4 * 60_000)
  commit(5)
  expect(trail.commitStats().perMin).toBe(3)

  vi.advanceTimersByTime(58 * 60_000)
  expect(trail.commitStats().perMin).toBe(0.1)
  vi.advanceTimersByTime(60 * 60_000)
  expect(trail.commitStats().perMin).toBe(0)
})

it('names the looping component in a stream frame report', async () => {
  expect(commitTrail()).toBe('')
  const devtools = vi.fn()
  globalThis.__REACT_DEVTOOLS_GLOBAL_HOOK__ = { supportsFiber: true, inject: () => 7, onCommitFiberRoot: devtools }
  installCommitTrail()
  await stubDom()
  const { createRoot } = await import('react-dom/client')
  const thrown: string[] = []
  const root = document.getElementById('root')
  if (!root) throw new Error('#root is missing')
  const reactRoot = createRoot(root, { onUncaughtError: e => void thrown.push(String(e)) })
  // A scheduler task left behind reads `window` after teardown and fails another file.
  onTestFinished(async () => {
    reactRoot.unmount()
    for (let i = 0; i < 20; i++) await setImmediate()
  })
  reactRoot.render(<Shell />)
  await vi.waitFor(() => expect(thrown).not.toEqual([]), { timeout: 30000 })

  reportOnce('stream frame: ' + thrown[0], 'the stack')

  const [, detail] = reportPageError.mock.calls[0]
  const [route, commits, stack] = detail.split('\n')
  expect([route, stack]).toEqual(['route: #/tasks', 'the stack'])
  const [, own, other] = commits.split('; ')
  expect(own).toMatch(/^own update: Looper×\d{2}$/)
  expect(other).toMatch(/^other renders: Child×\d{2,3}, /)
  expect(other).toContain('Idle×1')
  expect(devtools).toHaveBeenCalled()
  expect(devtools.mock.calls[0][0]).toBe(7)
})

// Shares react-dom and its hook with the test above, so it starts an empty hour.
it("a commit counts each section's components and the rest as shell", async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(Date.now() + 120 * 60_000)
  const { createRoot } = await import('react-dom/client')
  const { flushSync } = await import('react-dom')
  const host = document.createElement('div')
  const reactRoot = createRoot(host)
  onTestFinished(async () => {
    reactRoot.unmount()
    for (let i = 0; i < 20; i++) await setImmediate()
    vi.useRealTimers()
  })
  const Still = memo(function Still() {
    return (
      <PageSection section="reviews">
        <Child n={0} />
      </PageSection>
    )
  })
  const Page = ({ n }: { n: number }) => (
    <>
      <PageSection section="issues">
        <Child n={n} />
        <Child n={-n} />
      </PageSection>
      <PageSection section="gallery">
        <Child n={n} />
      </PageSection>
      <Still />
    </>
  )
  const stats = () => commitStats().sections.map(s => [s.id, s.commits, s.perCommit])

  flushSync(() => reactRoot.render(<Page n={1} />))
  // Page, Still and the unknown section's Child are shell; the markers count nowhere.
  expect(stats()).toEqual([
    ['issues', 1, 2],
    ['tasks', 0, 0],
    ['reviews', 1, 1],
    ['patrol', 0, 0],
    ['shell', 1, 3],
  ])

  flushSync(() => reactRoot.render(<Page n={2} />))
  expect(stats()).toEqual([
    ['issues', 2, 2],
    ['tasks', 0, 0],
    ['reviews', 1, 1],
    ['patrol', 0, 0],
    ['shell', 2, 2.5],
  ])

  vi.setSystemTime(Date.now() + 61 * 60_000)
  expect(stats().map(([, commits]) => commits)).toEqual([0, 0, 0, 0, 0])
})
