// @vitest-environment node
import { describe, expect, it } from 'vitest'

import { EVENT_KINDS } from '../api/manifest'
import { isChatter, lineOf, lookOf, refsOf, setChatter, tableKinds, UNPUBLISHED } from './events'

import type { Event } from '../api/journal'

const ev = (over: Partial<Event>): Event => ({ seq: 1, at: 1, kind: 'x', actor: 'patrol', ...over })

const published = (kind: string) =>
  Object.keys(EVENT_KINDS).some(k => (k.endsWith('.*') ? kind.startsWith(k.slice(0, -1)) : kind === k))

describe('lookOf', () => {
  it('lists no kind the manifest lacks besides the unpublished ones', () => {
    const unpublished: readonly string[] = UNPUBLISHED
    expect(tableKinds().filter(k => !unpublished.includes(k) && !published(k))).toEqual([])
    expect(unpublished.filter(published)).toEqual([])
  })

  it('knows the Go kinds', () => {
    expect(lookOf('call.denied').tone).toBe('fail')
    expect(lookOf('item.asked').tone).toBe('you')
    expect(lookOf('mr.changed').family).toBe('mr')
  })

  it('gives an unknown kind a generic look with a tone from its last word', () => {
    const l = lookOf('brand.new.failed')
    expect(l.tone).toBe('fail')
    expect(l.verb).toBe('brand new failed')
    expect(l.icon).toBeTruthy()
    expect(lookOf('review.approved').tone).toBe('done')
    expect(lookOf('zzz').tone).toBe('idle')
    expect(lookOf('').verb).toBe('event')
  })
})

describe('lineOf', () => {
  it('reads a known kind from its text and payload', () => {
    expect(lineOf(ev({ kind: 'call.denied', text: 'git push', payload: { reason: 'history is patrol only' } }))).toBe(
      '✕ git push · history is patrol only',
    )
    expect(lineOf(ev({ kind: 'item.state', payload: { from: 'open', to: 'working' } }))).toBe('open → working')
    expect(lineOf(ev({ kind: 'mr.changed', text: 'pictures!7 landed' }))).toBe('pictures!7 landed')
    expect(lineOf(ev({ kind: 'say', session: 'K-1', text: 'go on' }))).toBe('→ K-1 · go on')
  })

  it('never breaks on an unknown kind or a payload of another shape', () => {
    expect(lineOf(ev({ kind: 'future.thing' }))).toBe('future thing')
    expect(lineOf(ev({ kind: 'future.thing', text: 'with text' }))).toBe('with text')
    expect(lineOf(ev({ kind: 'item.state', payload: 'oops' }))).toBe('moved')
    expect(lineOf(ev({ kind: 'call.denied', text: 'x', payload: [1] }))).toBe('✕ x')
  })
})

describe('isChatter / refsOf', () => {
  it('follows the list the board carries', () => {
    setChatter(['session.busy', 'call.allowed'])
    expect(isChatter('session.busy')).toBe(true)
    expect(isChatter('call.allowed')).toBe(true)
    expect(isChatter('call.denied')).toBe(false)
    setChatter([])
    expect(isChatter('session.busy')).toBe(false)
  })

  it('names the entities an event concerns', () => {
    expect(refsOf(ev({ item: 4, task: 'K-1', session: 'K-1' })).map(r => r.text)).toEqual(['#4', 'K-1'])
  })
})
