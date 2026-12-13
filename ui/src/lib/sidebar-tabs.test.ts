import { describe, expect, it } from 'vitest'

import sidebar from '../../../cmux/patrol.js?raw'

type Row = {
  surface: string
  title: string
  active: boolean
  agent?: unknown
}
type Tab = {
  surfaceId: string
  title: string
  type?: string
  focused?: boolean
}
type Workspace = {
  id: string
  selected: boolean
  tabs: Tab[]
  agents?: { surfaceId: string; status: string }[]
}

const from = sidebar.indexOf('const isTerm')
const to = sidebar.indexOf('// The page on screen')
const tabRows: (w: Workspace) => Row[] = new Function(`${sidebar.slice(from, to)}\nreturn tabRows`)()

const tabs: Tab[] = [
  { surfaceId: 's1', title: 'one', focused: true },
  { surfaceId: 's2', title: 'two' },
]

describe('tabRows', () => {
  it('lists every terminal tab of the open workspace, only the focused one active', () => {
    const rows = tabRows({ id: 'w', selected: true, tabs })
    expect(rows.map(r => r.surface)).toEqual(['s1', 's2'])
    expect(rows.map(r => r.active)).toEqual([true, false])
  })

  it('lists only the asking tabs of a closed workspace', () => {
    const rows = tabRows({ id: 'w', selected: false, tabs, agents: [{ surfaceId: 's2', status: 'needs_input' }] })
    expect(rows.map(r => r.surface)).toEqual(['s2'])
    expect(rows[0].active).toBe(false)
  })

  it('lists nothing for one terminal tab beside a card tab', () => {
    const card = { surfaceId: 's3', title: 'task.md' }
    expect(tabRows({ id: 'w', selected: true, tabs: [tabs[0], card] })).toEqual([])
  })

  it('lists a browser tab beside a terminal tab of the open workspace', () => {
    const browser = { surfaceId: 's4', title: 'docs', type: 'browser' }
    const rows = tabRows({ id: 'w', selected: true, tabs: [tabs[0], browser] })
    expect(rows.map(r => r.surface)).toEqual(['s1', 's4'])
    expect(rows[1].title).toBe('docs')
    expect(rows[1].agent).toBeUndefined()
  })

  it('titles an untitled browser tab', () => {
    const browser = { surfaceId: 's4', title: '', type: 'browser' }
    expect(tabRows({ id: 'w', selected: true, tabs: [tabs[0], browser] })[1].title).toBe('browser')
  })

  it('hides browser tabs of a closed workspace', () => {
    const browser = { surfaceId: 's4', title: 'docs', type: 'browser' }
    const rows = tabRows({
      id: 'w',
      selected: false,
      tabs: [...tabs, browser],
      agents: [{ surfaceId: 's2', status: 'needs_input' }],
    })
    expect(rows.map(r => r.surface)).toEqual(['s2'])
  })

  it('lists nothing for one browser tab alone', () => {
    const browser = { surfaceId: 's4', title: 'docs', type: 'browser' }
    expect(tabRows({ id: 'w', selected: true, tabs: [browser] })).toEqual([])
  })
})
