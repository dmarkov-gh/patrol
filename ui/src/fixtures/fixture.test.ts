import { afterEach, describe, expect, it, vi } from 'vitest'

import { fixtureRead, fixtureState, isFixture } from './fixture'

const mark = () => {
  const m = document.createElement('meta')
  m.name = 'patrol-fixture'
  document.head.appendChild(m)
}

describe('fixture page', () => {
  afterEach(() => {
    document.querySelector('meta[name="patrol-fixture"]')?.remove()
    history.replaceState(null, '', '/')
  })

  it('honours ?state= when the page carries the meta, whatever the port', () => {
    mark()
    history.replaceState(null, '', '/patrol?state=armed')

    expect(isFixture()).toBe(true)
    expect(fixtureState()).toBe('armed')
  })

  it('ignores ?state= without the meta', () => {
    history.replaceState(null, '', '/patrol?state=armed')

    expect(isFixture()).toBe(false)
    expect(fixtureState()).toBeNull()
  })

  it('fails a read once under ?state=read-retry, not counting an aborted one, and holds the repeat', async () => {
    mark()
    history.replaceState(null, '', '/patrol?state=read-retry')
    const path = '/patrol/api/feature/tasks/sessions'
    const aborted = new AbortController()
    const first = fixtureRead(path, aborted.signal)
    aborted.abort()
    await expect(first).rejects.toThrow()
    await expect(fixtureRead(path)).rejects.toThrow()

    const settled = vi.fn()
    void fixtureRead(path)?.catch(settled)
    await Promise.resolve()
    await Promise.resolve()

    expect(settled).not.toHaveBeenCalled()
    expect(fixtureRead('/patrol/api/config')).toBeUndefined()
  })
})
