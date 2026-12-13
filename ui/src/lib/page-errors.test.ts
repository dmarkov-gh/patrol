import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

import { installCommitTrail } from './commit-trail'
import { installPageErrors, reportOnce } from './page-errors'
import { noteUpdate } from './update-trail'

const reportPageError = vi.hoisted(() => vi.fn())
vi.mock('./api', () => ({ reportPageError }))

const rejection = (reason: unknown) => {
  const e = new Event('unhandledrejection')
  Object.assign(e, { reason })
  return e
}

describe('installPageErrors', () => {
  beforeAll(installPageErrors)
  beforeEach(() => reportPageError.mockReset())

  it('reports an uncaught error once, with its stack', () => {
    const error = new Error('first boom')
    window.dispatchEvent(new ErrorEvent('error', { message: 'first boom', error }))
    expect(reportPageError).toHaveBeenCalledTimes(1)
    expect(reportPageError).toHaveBeenCalledWith('first boom', 'route: #/\n' + error.stack)
    window.dispatchEvent(new ErrorEvent('error', { message: 'first boom', error }))
    expect(reportPageError).toHaveBeenCalledTimes(1)
  })

  it('reports an error with no object by its message', () => {
    window.dispatchEvent(new ErrorEvent('error', { message: 'Script error.' }))
    expect(reportPageError).toHaveBeenCalledWith('Script error.', 'route: #/')
  })

  it('puts the route and the measured trail ahead of the stack', () => {
    history.replaceState(null, '', '/#/issues')
    noteUpdate('Fold')
    noteUpdate('ChipLine')
    noteUpdate('ChipLine')
    const error = new Error('loop boom')
    window.dispatchEvent(new ErrorEvent('error', { message: 'loop boom', error }))
    expect(reportPageError).toHaveBeenCalledWith(
      'loop boom',
      'route: #/issues\nmeasured: ChipLine×2, Fold×1\n' + error.stack,
    )
    history.replaceState(null, '', '/')
  })

  it('adds a commits line ahead of the stack to a #185 report alone, with an empty update trail', () => {
    vi.useFakeTimers({ now: Date.now() + 60_000 })
    installCommitTrail()
    const node = { flags: 0, type: null, memoizedProps: {}, alternate: null, child: null, sibling: null }
    const looper = { ...node, tag: 0, flags: 1, type: { name: 'Looper' } }
    const current = { ...node, tag: 3, child: { ...looper, alternate: looper } }
    globalThis.__REACT_DEVTOOLS_GLOBAL_HOOK__?.onCommitFiberRoot?.(1, { current })

    reportOnce('stream frame: Minified React error #185; visit …', 'frame stack')
    reportOnce('stream frame: Minified React error #31; visit …', 'other stack')

    expect(reportPageError.mock.calls.map(([, detail]) => detail)).toEqual([
      'route: #/\ncommits: last 1; own update: Looper×1\nframe stack',
      'route: #/\nother stack',
    ])
    vi.useRealTimers()
  })

  it('reports an unhandled rejection once, an Error by its stack and anything else as text', () => {
    const reason = new Error('rejected')
    window.dispatchEvent(rejection(reason))
    window.dispatchEvent(rejection(reason))
    window.dispatchEvent(rejection('plain reason'))
    expect(reportPageError.mock.calls).toEqual([
      ['rejected', expect.stringContaining(reason.stack ?? '')],
      ['plain reason', expect.stringMatching(/^route: #\//)],
    ])
  })
})
