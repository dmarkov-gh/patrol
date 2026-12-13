// @vitest-environment node
import { describe, expect, it } from 'vitest'

import sidebar from '../../../cmux/patrol.js?raw'

type Row = {
  key: string
  type: string
  ws?: { id: string }
  route?: string
  lit?: string[]
  entry?: boolean
  shape?: string
}
type Selected = { id: string; description?: string }

const from = sidebar.indexOf('// lit-row:start')
const to = sidebar.indexOf('// lit-row:end')
type TermLocal = { tap?: { key: string; sel: string; at: number } | null; now?: number }
type PageLocal = { tap?: { key: string; page: string; at: number } | null; now?: number }
const built: {
  terminalRow: (rows: Row[], selected?: Selected, local?: TermLocal) => string
  pageRow: (page: string, noDockPage: boolean, rows: Row[], local?: PageLocal) => string
  moveOrder: (all: string[], listed: { type: string; id?: string }[], id: string, index: number) => string[] | null
  chatTitle: (
    s: { name: string; title?: string },
    w: { agents?: { title?: string }[]; latestPrompt?: string },
  ) => string
  groupRows: (
    rows: { key: string; type: string; id?: string; ws?: { group?: string } }[],
    groups: { id: string; name: string; collapsed?: boolean }[],
    collapsed: Record<string, boolean>,
  ) => { key: string; type: string; id?: string; name?: string; collapsed?: boolean; group?: string }[]
  featureTone: (tone: string, colors: Record<string, string>) => string
} = new Function(
  `${sidebar.slice(from, to)}\nreturn { terminalRow, pageRow, moveOrder, chatTitle, groupRows, featureTone }`,
)()
const { terminalRow, pageRow, moveOrder, chatTitle, groupRows, featureTone } = built

const wFrom = sidebar.indexOf('const lastSegment')
const wTo = sidebar.indexOf('function workspaceRow')
const workspaceTitle: (w: { title?: string; directory?: string }) => string = new Function(
  `${sidebar.slice(wFrom, wTo)}\nreturn workspaceTitle`,
)()

const rows: Row[] = [
  { key: 'h:P', type: 'terminal', ws: { id: 'P' } },
  { key: 'l:steward', type: 'published', shape: 'leader', route: 'issues' },
  { key: 'l:foreman', type: 'published', shape: 'leader', route: 'tasks', lit: ['tasks', 'chats', 'task'] },
  { key: 't:DEMO-1', type: 'published', shape: 'task', route: 'task/DEMO-1' },
  { key: 'p:7', type: 'published', shape: 'part', route: 'task/DEMO-1/part/7', lit: ['task/DEMO-1'] },
  { key: 'l:inspector', type: 'published', shape: 'leader', route: 'reviews' },
  { key: 'r:4', type: 'published', route: 'reviews/4' },
  { key: 'x:chat-1', type: 'chat', ws: { id: 'C' } },
  { key: 'pin:3', type: 'published', route: 'patrol/feature/c' },
  { key: 'pin:4', type: 'published', entry: true, route: 'patrol/feature/d:sub' },
  { key: 'f:a:all', type: 'published', route: 'patrol/feature/a' },
  { key: 'f:a:runs', type: 'published', route: 'patrol/feature/a', lit: ['patrol/feature/a/runs', 'workspaces/A'] },
  { key: 'f:a:old', type: 'published' },
  { key: 's:workspaces', type: 'section' },
  { key: 'o:W', type: 'workspace', ws: { id: 'W' } },
]

describe('pageRow', () => {
  it.each([
    ['patrol', 'patrol'],
    ['issues', 'l:steward'],
    ['issues/board', 'l:steward'],
    ['tasks', 'l:foreman'],
    ['task/DEMO-1', 't:DEMO-1'],
    ['task/DEMO-1/part/7', 't:DEMO-1'],
    ['task/DEMO-9', 'l:foreman'],
    ['reviews', 'l:inspector'],
    ['reviews/4', 'r:4'],
    ['reviews/4/log', 'r:4'],
    ['reviews/45', 'l:inspector'],
    ['reviews/9', 'l:inspector'],
    ['patrol/feature/a', 'f:a:all'],
    ['patrol/feature/a/runs/7', 'f:a:runs'],
    ['patrol/feature/ab', 'patrol'],
    ['patrol/feature/c', 'pin:3'],
    ['patrol/feature/d%2Fsub', 'pin:4'],
    ['patrol/feature/d/sub', 'pin:4'],
    ['workspaces/A', 'f:a:runs'],
    ['workspaces', ''],
    ['workspaces/W', ''],
  ])('maps %s to one row', (page, want) => {
    expect(pageRow(page, false, rows)).toBe(want)
  })

  it('maps chats to the foreman whichever workspace is selected', () => {
    expect(pageRow('chats', false, rows)).toBe('l:foreman')
  })

  it('maps an unknown page to no row', () => {
    expect(pageRow('nowhere', false, rows)).toBe('')
  })

  it('shows no row with no Dock page and no tap', () => {
    expect(pageRow('tasks', true, rows)).toBe('')
    expect(pageRow('', false, rows)).toBe('')
  })

  describe('tap', () => {
    const tap = (key: string, at = 100, page = 'tasks') => ({ key, page, at })

    it('shows a tapped row before the page moves', () => {
      expect(pageRow('tasks', false, rows, { tap: tap('l:inspector'), now: 101 })).toBe('l:inspector')
      expect(pageRow('tasks', false, rows, { tap: tap('patrol'), now: 101 })).toBe('patrol')
      expect(pageRow('tasks', true, rows, { tap: tap('l:inspector'), now: 101 })).toBe('l:inspector')
    })

    it('gives way once the page moves', () => {
      expect(pageRow('reviews', false, rows, { tap: tap('o:W'), now: 101 })).toBe('l:inspector')
    })

    it('gives way when the hold expired or the row is gone', () => {
      expect(pageRow('tasks', false, rows, { tap: tap('o:W'), now: 105 })).toBe('l:foreman')
      expect(pageRow('tasks', false, rows, { tap: tap('o:Z'), now: 101 })).toBe('l:foreman')
      expect(pageRow('tasks', true, rows, { tap: tap('o:W'), now: 105 })).toBe('')
    })

    it('is not pending on the open page', () => {
      const local = { tap: tap('l:foreman'), now: 101 }
      expect(pageRow('tasks', false, rows, local)).toBe(pageRow('tasks', false, rows))
    })
  })
})

describe('chatTitle', () => {
  const wrapped = '<agent-message from="steward">hi</agent-message>'

  it('names an agent chat by its agent', () => {
    const w = { agents: [{ title: wrapped }], latestPrompt: wrapped }
    expect(chatTitle({ name: 'chat-agent-mechanic', title: 'mechanic' }, w)).toBe('mechanic')
  })

  it('skips a wrapped message', () => {
    const s = { name: 'chat-3', title: 'new chat' }
    expect(chatTitle(s, { agents: [{ title: wrapped }], latestPrompt: wrapped })).toBe('new chat')
  })

  it('keeps a retitled chat', () => {
    const w = { agents: [{ title: 'other' }], latestPrompt: 'why does X' }
    expect(chatTitle({ name: 'chat-3', title: 'Queue lag' }, w)).toBe('Queue lag')
  })

  it('falls back to the prompt', () => {
    const s = { name: 'chat-3', title: 'new chat' }
    expect(chatTitle(s, { agents: [{ title: wrapped }], latestPrompt: 'why does X' })).toBe('why does X')
  })
})

describe('terminalRow', () => {
  const patrol = { id: 'P', description: '{"name":"patrol","page":"reviews"}' }

  it('shows the row of the selected workspace', () => {
    expect(terminalRow(rows, { id: 'W' })).toBe('o:W')
    expect(terminalRow(rows, { id: 'C' })).toBe('x:chat-1')
    expect(terminalRow(rows, patrol)).toBe('h:P')
  })

  it('finds a chat row in the chat block', () => {
    const main = rows.filter(r => r.type !== 'chat')
    const chats = rows.filter(r => r.type === 'chat')
    expect(terminalRow([...main, ...chats], { id: 'C' })).toBe('x:chat-1')
  })

  it('shows no row without a selection or a row', () => {
    expect(terminalRow(rows)).toBe('')
    expect(terminalRow(rows, { id: 'Z' })).toBe('')
    expect(terminalRow(rows, { id: 'T' })).toBe('')
  })

  describe('tap', () => {
    const tap = (key: string, at = 100, sel = 'W') => ({ key, sel, at })

    it('shows a tapped row until the selection moves', () => {
      expect(terminalRow(rows, { id: 'W' }, { tap: tap('o:W'), now: 101 })).toBe('o:W')
      expect(terminalRow(rows, { id: 'Z' }, { tap: tap('o:W', 100, 'Z'), now: 101 })).toBe('o:W')
      expect(terminalRow(rows, { id: 'C' }, { tap: tap('o:W'), now: 101 })).toBe('x:chat-1')
    })

    it('shows the tapped app row', () => {
      expect(terminalRow(rows, { id: 'W' }, { tap: tap('h:P'), now: 101 })).toBe('h:P')
    })

    it('gives way when the hold expired or the row is gone', () => {
      expect(terminalRow(rows, { id: 'C' }, { tap: tap('o:W', 100, 'C'), now: 105 })).toBe('x:chat-1')
      expect(terminalRow(rows, { id: 'C' }, { tap: tap('o:Z', 100, 'C'), now: 101 })).toBe('x:chat-1')
    })
  })
})

describe('workspaceTitle', () => {
  it.each([
    ['~/projects/patrol> caffeinate', '/a/patrol', 'caffeinate'],
    ['~/projects/patrol', '/a/patrol', 'patrol'],
    ['/a/b/patrol', '/a/b/patrol', 'patrol'],
    ['notes', '/a/b', 'notes'],
    ['Compare a > b', '/a/b', 'Compare a > b'],
  ])('names %s', (title, directory, want) => {
    expect(workspaceTitle({ title, directory })).toBe(want)
  })
})

describe('moveOrder', () => {
  const all = ['P', 'A', 'B', 'C', 'X']
  const listed = [
    { type: 'workspace', id: 'A' },
    { type: 'tab' },
    { type: 'workspace', id: 'B' },
    { type: 'workspace', id: 'C' },
  ]

  it('drops before the listed workspace at the index, keeping unlisted ones in place', () => {
    expect(moveOrder(all, listed, 'C', 0)).toEqual(['P', 'C', 'A', 'B', 'X'])
    expect(moveOrder(all, listed, 'A', 3)).toEqual(['P', 'B', 'A', 'C', 'X'])
  })

  it('drops after the last listed workspace past the end', () => {
    expect(moveOrder(all, listed, 'A', 4)).toEqual(['P', 'B', 'C', 'A', 'X'])
  })

  it('moves nothing onto its own place', () => {
    expect(moveOrder(all, listed, 'A', 0)).toBeNull()
  })

  it('skips group rows', () => {
    const grouped = [
      { type: 'workspace', id: 'A' },
      { type: 'group', id: 'G' },
      { type: 'workspace', id: 'B' },
      { type: 'workspace', id: 'C' },
    ]
    expect(moveOrder(all, grouped, 'C', 1)).toEqual(['P', 'A', 'C', 'B', 'X'])
    expect(moveOrder(all, grouped, 'A', 4)).toEqual(['P', 'B', 'C', 'A', 'X'])
  })
})

describe('groupRows', () => {
  const ws = (id: string, group?: string) => ({ key: 'o:' + id, type: 'workspace', id, ws: { group } })
  const groups = [{ id: 'G', name: 'Work' }]
  const keys = (rs: { key: string }[]) => rs.map(r => r.key)

  it('puts a group header at its first member and gathers members under it', () => {
    const out = groupRows([ws('A'), ws('B', 'G'), ws('C'), ws('D', 'G')], groups, {})
    expect(keys(out)).toEqual(['o:A', 'g:G', 'o:B', 'o:D', 'o:C'])
    expect(out[1]).toEqual({ key: 'g:G', type: 'group', id: 'G', name: 'Work', collapsed: false })
    expect(out[2].group).toBe('G')
    expect(out[0].group).toBeUndefined()
  })

  it('hides a collapsed group members', () => {
    const rows = [ws('A'), ws('B', 'G'), { key: 'k:B:1', type: 'tab' }, ws('C', 'G')]
    const out = groupRows(rows, [{ id: 'G', name: 'Work', collapsed: true }], {})
    expect(keys(out)).toEqual(['o:A', 'g:G'])
    expect(out[1].collapsed).toBe(true)
  })

  it('keeps a tab row with its workspace', () => {
    const rows = [ws('B', 'G'), { key: 'k:B:1', type: 'tab' }, ws('A')]
    expect(keys(groupRows(rows, groups, {}))).toEqual(['g:G', 'o:B', 'k:B:1', 'o:A'])
  })

  it('lets the local override win over cmux collapsed', () => {
    const rows = [ws('B', 'G')]
    expect(keys(groupRows(rows, groups, { G: true }))).toEqual(['g:G'])
    expect(keys(groupRows(rows, [{ id: 'G', name: 'Work', collapsed: true }], { G: false }))).toEqual(['g:G', 'o:B'])
  })

  it('ignores a group with no listed member and a workspace whose group is unknown', () => {
    const out = groupRows([ws('A', 'Z'), ws('B')], [...groups, { id: 'E', name: 'Empty' }], {})
    expect(keys(out)).toEqual(['o:A', 'o:B'])
  })
})

describe('featureTone', () => {
  const palette = sidebar.indexOf('const C = ')
  const colors: Record<string, string> = new Function(
    `${sidebar.slice(palette, sidebar.indexOf('\n', palette))}\nreturn C`,
  )()

  it('has seven colours', () => {
    expect(new Set(Object.values(colors)).size).toBe(7)
  })

  it.each(['work', 'you', 'fail', 'done', 'idle', 'claude', 'team'])('maps %s to its colour', tone => {
    expect(colors[tone]).toBeTruthy()
    expect(featureTone(tone, colors)).toBe(colors[tone])
  })

  it('maps an unknown tone to idle', () => {
    expect(featureTone('bogus', colors)).toBe(colors.idle)
  })
})
