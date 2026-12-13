import { afterEach, describe, expect, it } from 'vitest'

import { fixtureState, isFixture } from './fixture'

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
})
