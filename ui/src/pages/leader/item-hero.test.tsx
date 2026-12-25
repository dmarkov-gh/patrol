import { cleanup, render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { setRegistry } from '../../lib/registry'
import { ItemHero, itemRole } from './item-hero'

import type { ItemView } from '../../api/tracker'
import type { SessionRow, TalkRow, UserAct } from '../../lib/types'

const hold = vi.hoisted((): { sessions: SessionRow[]; talk: TalkRow[]; acts: UserAct[] } => ({
  sessions: [],
  talk: [],
  acts: [],
}))

vi.mock('../../lib/store', async orig => {
  const real = await orig<typeof import('../../lib/store')>()
  const { testBoard } = await import('../../fixtures/test-board')
  const b = () => testBoard({ sessions: hold.sessions, talk: hold.talk, user_acts: hold.acts })
  return { ...real, useBoard: b, useLoadedBoard: b }
})

const item = (state: string, steps: string[] = []) =>
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  ({ id: 7, kind: 'review', state, trail: steps.map(step => ({ step })) }) as unknown as ItemView

const session = (name: string, busy = true): SessionRow => ({
  name,
  kind: 'step',
  item: 'review',
  state: 'running',
  busy,
})

beforeEach(() => {
  hold.sessions = []
  hold.talk = []
  hold.acts = []
  setRegistry({
    roles: [
      { key: 'reviewer', label: 'Reviewer', name: 'Revnick', critter: 'reviewer', verb: 'reviewing' },
      { key: 'editor', label: 'Editor', name: 'Ednick', critter: 'editor', verb: 'editing' },
    ],
    steps: [
      { key: 'review', stage: 'review', role: 'reviewer' },
      { key: 'edit', stage: 'review', role: 'editor' },
      { key: 'answer', stage: 'review', role: 'reviewer' },
      { key: 'noting', stage: 'review', role: '' },
    ],
    stages: ['review'],
    routes: [],
    moved: {},
  })
})

afterEach(cleanup)

describe('itemRole', () => {
  it('picks the running step session whatever the item state', () => {
    const s = { kind: 'step', name: 'item:7:editor:1' }
    expect(itemRole(item('new'), s, 'reviewer')).toBe('editor')
    expect(itemRole(item('working', ['review']), s, 'reviewer')).toBe('editor')
    expect(itemRole(undefined, s, 'reviewer')).toBe('editor')
  })

  it('takes the idle role for a session that is no step', () => {
    expect(itemRole(item('working'), { kind: 'chat', name: 'chat-review-7' }, 'reviewer')).toBe('reviewer')
  })

  it('falls back to the newest non-answer step while working', () => {
    expect(itemRole(item('working', ['review', 'edit']), undefined, 'reviewer')).toBe('editor')
    expect(itemRole(item('working', ['review', 'edit', 'answer']), undefined, 'reviewer')).toBe('editor')
    expect(itemRole(item('working', ['edit', 'noting']), undefined, 'reviewer')).toBe('reviewer')
    expect(itemRole(item('working'), undefined, 'reviewer')).toBe('reviewer')
  })

  it.each(['new', 'waiting', 'asking', 'done'])('falls back to the idle role on a %s item', state => {
    expect(itemRole(item(state, ['edit']), undefined, 'reviewer')).toBe('reviewer')
    expect(itemRole(undefined, undefined, 'reviewer')).toBe('reviewer')
  })
})

describe('ItemHero', () => {
  const draw = (c: ItemView, extra: { bare?: boolean } = {}) =>
    render(
      <ItemHero
        c={c}
        idle={{ role: 'reviewer', critter: { kind: 'reviewer', name: 'item:7' } }}
        word={{ state: 'working', tone: 'work' }}
        title="!7"
        actions={[]}
        {...extra}
      />,
    ).container

  it('keeps the state word and dot beside the title, the title capped at 60%', () => {
    const line = draw(item('working')).querySelector('[data-hero] .font-semibold')
    expect(line?.textContent).toContain('working')
    expect(line?.querySelector('[data-now]')).not.toBeNull()
    expect(line?.firstElementChild?.className).toContain('max-w-[60%]')
  })

  it('drops the state word and dot with bare, the title uncapped', () => {
    const line = draw(item('working'), { bare: true }).querySelector('[data-hero] .font-semibold')
    expect(line?.textContent).not.toContain('working')
    expect(line?.querySelector('[data-now]')).toBeNull()
    expect(line?.firstElementChild?.className).not.toContain('max-w-[60%]')
  })

  const labels = (box: HTMLElement) =>
    [...box.querySelectorAll('svg[aria-label]')].map(n => n.getAttribute('aria-label'))

  it('draws the session critter busy', () => {
    hold.sessions = [session('item:7:editor:1')]
    expect(labels(draw(item('working', ['edit'])))).toContain('hedgehog busy')
  })

  it('draws the idle critter at rest when no session runs', () => {
    const got = labels(draw(item('waiting')))
    expect(got).toContain('meerkat rest')
    expect(got.some(l => l?.includes('hedgehog'))).toBe(false)
  })

  const now = () => Math.floor(Date.now() / 1000)
  const cells = (box: HTMLElement) => [...box.querySelectorAll('[style*="grid-column"]')].map(c => c.textContent ?? '')

  it('draws the talk of the doer with patrol as a Talk spot', () => {
    hold.sessions = [session('item:7:editor:1')]
    hold.talk = [
      { at: now(), session: 'item:7:editor:1', text: 'review show 7' },
      { at: now(), session: 'item:8:editor:1', text: 'review show 8' },
    ]
    const got = cells(draw(item('working', ['edit'])))
    expect(got).toHaveLength(1)
    expect(got[0]).toContain('Talk')
    expect(got[0]).toContain('review show 7')
    expect(got[0]).not.toContain('review show 8')
  })

  const ended = (state: string, result: string, ago: number, extra: Record<string, unknown> = {}) =>
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    ({
      id: 7,
      kind: 'review',
      state,
      attempt: 1,
      created: now() - 3600,
      trail: [{ step: 'edit', attempt: 1, result, ended: now() - ago }],
      ...extra,
    }) as unknown as ItemView

  const drawWaits = (c: ItemView) =>
    render(
      <ItemHero
        c={c}
        idle={{ role: 'reviewer', critter: { kind: 'reviewer', name: 'item:7' } }}
        word={{ state: 'working', tone: 'work' }}
        waits="Waits for team review"
        title="!7"
        actions={[]}
      />,
    ).container

  it('says the wait in tone idle, never On it or no step running', () => {
    const box = drawWaits(ended('working', 'ok', 30))
    expect(box.textContent).toContain('Waits for team review')
    expect(box.textContent).not.toContain('On it')
    expect(box.textContent).not.toContain('no step running')
    expect(labels(box)).toContain('meerkat rest')
  })

  it('says the state word, not On it, for a working item with no session', () => {
    const box = draw(item('working'))
    expect(box.textContent).not.toContain('On it')
    expect(box.textContent).toContain('working')
  })

  it('says no step running only with no agent and no open step', () => {
    const open = ended('working', 'ok', 30, { trail: [{ step: 'edit', attempt: 1 }] })
    expect(draw(open).textContent).not.toContain('no step running')
    cleanup()
    hold.sessions = [session('item:7:editor:1')]
    expect(draw(item('working')).textContent).not.toContain('no step running')
    cleanup()
    hold.sessions = []
    expect(draw(item('working')).textContent).toContain('no step running')
  })

  it('draws the fail pose for a failed newest step of an open item only', () => {
    const slump = (box: HTMLElement) => box.querySelector('[data-body="slump"]')
    expect(slump(draw(ended('working', 'failed', 30)))).not.toBeNull()
    cleanup()
    expect(slump(draw(ended('working', 'ok', 30)))).toBeNull()
    cleanup()
    expect(slump(draw(ended('done', 'failed', 30)))).toBeNull()
  })

  it('follows the away rule: the away scene after 15 minutes, the critter before', () => {
    expect(labels(drawWaits(ended('working', 'ok', 20 * 60)))).not.toContain('meerkat rest')
    cleanup()
    expect(labels(drawWaits(ended('working', 'ok', 60)))).toContain('meerkat rest')
    cleanup()
    const running = ended('working', 'ok', 20 * 60, { trail: [{ step: 'team-review', attempt: 1 }] })
    expect(labels(drawWaits(running))).toContain('meerkat rest')
  })

  it('draws the user act on the item as a You spot, and none on another item', () => {
    hold.acts = [{ kind: 'post', target: 'review:7', at: now() }]
    expect(cells(draw(item('waiting')))).toEqual([expect.stringContaining('posted findings')])
    cleanup()
    hold.acts = [{ kind: 'post', target: 'review:8', at: now() }]
    expect(cells(draw(item('waiting')))).toEqual([])
  })
})
