// @vitest-environment node
import { describe, expect, it } from 'vitest'

import demoSrc from '../../../cmux/demo.js?raw'
import sidebarSrc from '../../../cmux/patrol.js?raw'

// A stand-in for cmux's sidebar runtime: views are nodes that record their chained props, signals are plain cells and
// computed values recompute on each read, so a walk always sees the current state.
type Node = { kind: string; args: unknown[]; mods: Record<string, unknown[]>; kids: () => Node[] }
type Demo = {
  board: Record<string, unknown>
  calls: { method: string; params: Record<string, unknown> }[]
  publish: () => void
  fail: (method: string) => void
  corrupt: () => void
  clipboard: { write: (text: unknown) => boolean }
  cmux: (method: string, params?: Record<string, unknown>) => void
  data: { workspaces: () => { id: string; title?: string; agents?: { status: string }[] }[] }
}

const isNode = (v: unknown): v is Node => typeof v === 'object' && v !== null && 'kind' in v && 'mods' in v
const nodes = (v: unknown): Node[] => (Array.isArray(v) ? v.filter(isNode) : [])
const field = (v: unknown, key: string): unknown =>
  typeof v === 'object' && v !== null ? Reflect.get(v, key) : undefined
const value = (v: unknown): unknown => (typeof v === 'function' ? v() : v)

function call(fn: unknown, ...args: unknown[]): unknown {
  if (typeof fn !== 'function') throw new Error('not a handler')
  return fn(...args)
}

function must<T>(v: T | undefined, what: string): T {
  if (v === undefined) throw new Error('no ' + what)
  return v
}

function node(kind: string, args: unknown[], kids: () => Node[] = () => []): Node {
  const n: Node = { kind, args, mods: {}, kids }
  const proxy: Node = new Proxy(n, {
    get: (t, prop) =>
      typeof prop !== 'string' || prop in t
        ? Reflect.get(t, prop)
        : (...a: unknown[]) => {
            t.mods[prop] = a
            return proxy
          },
  })
  return proxy
}

const container = (kind: string) => (props: unknown, kids?: unknown) =>
  Array.isArray(props) ? node(kind, [], () => nodes(props)) : node(kind, [props], () => nodes(kids))

const listOf = (kind: string) => (o: unknown, tmpl: unknown) =>
  node(kind, [o], () => {
    const items = value(field(o, 'items'))
    return Array.isArray(items) ? items.map(it => call(tmpl, () => it)).filter(isNode) : []
  })

function boot(epoch: () => number = () => 1000): { root: () => Node; demo: Demo } {
  let root: unknown = null
  const runtime: Record<string, unknown> = {
    signal: (v: unknown) => {
      let cur = v
      return [() => cur, (next: unknown) => (cur = next)]
    },
    computed: (f: unknown) => f,
    sidebar: (f: unknown) => (root = f),
    VStack: container('VStack'),
    HStack: container('HStack'),
    ZStack: container('ZStack'),
    ForEach: listOf('ForEach'),
    Reorderable: listOf('Reorderable'),
    Text: (v: unknown) => node('Text', [v]),
    Image: (v: unknown) => node('Image', [v]),
    Button: (label: unknown, fn: unknown) => node('Button', [label, fn]),
    TextField: (v: unknown, o: unknown) => node('TextField', [v, o]),
    Spacer: () => node('Spacer', []),
    Divider: () => node('Divider', []),
    Circle: () => node('Circle', []),
    log: () => {},
  }
  runtime.epoch = epoch
  const names = Object.keys(runtime)
  const body = `${demoSrc}
const demo = patrolDemo(signal);
(function (data, cmux, clipboard) {
${sidebarSrc}
})({ clock: () => ({ epoch: epoch() }), workspaces: demo.data.workspaces, groups: demo.data.groups }, demo.cmux, demo.clipboard);
return demo;`
  const demo: Demo = new Function(...names, body)(...names.map(n => runtime[n]))
  return {
    root: () => {
      const r = call(root)
      if (!isNode(r)) throw new Error('no sidebar')
      return r
    },
    demo,
  }
}

function walk(n: Node, out: Node[] = []): Node[] {
  out.push(n)
  for (const k of n.kids()) walk(k, out)
  for (const k of nodes(n.mods.contextMenu?.[0])) walk(k, out)
  return out
}

const texts = (n: Node) =>
  walk(n)
    .filter(x => x.kind === 'Text')
    .map(x => String(value(x.args[0]) ?? ''))

// The innermost tappable view holding text.
function row(root: Node, text: string): Node {
  const hits = walk(root).filter(x => x.mods.onTap && texts(x).some(t => t.includes(text)))
  const exact = hits.filter(x => texts(x).includes(text))
  return must((exact.length ? exact : hits).sort((a, b) => walk(a).length - walk(b).length)[0], 'row with ' + text)
}

const tap = (n: Node) => call(n.mods.onTap?.[0])
const find = (n: Node, kind: string, arg?: string) =>
  must(
    walk(n).find(x => x.kind === kind && (arg === undefined || x.args[0] === arg)),
    kind + ' ' + (arg ?? ''),
  )

function menuItem(n: Node, label: string) {
  const b = walk(n).find(x => x.kind === 'Button' && String(value(x.args[0])).includes(label))
  call(must(b, 'menu item ' + label).args[1])
}

const submit = (root: Node, text: string) => call(field(find(root, 'TextField').args[1], 'onSubmit'), text)
const sent = (demo: Demo) =>
  demo.calls.filter(c => c.method === 'surface.send_text').map(c => String(c.params.text).trim())

describe('sidebar on the demo', () => {
  it('opens a task page without switching workspace', () => {
    const { root, demo } = boot()
    tap(row(root(), 'DEMO-102'))
    expect(sent(demo)).toEqual(['show task/DEMO-102'])
    expect(demo.calls.map(c => c.method)).not.toContain('workspace.select')
    expect(texts(root())).toContain('gateway')
  })

  it('opens leader, review and part pages', () => {
    const { root, demo } = boot()
    tap(row(root(), 'Reviews'))
    tap(row(root(), 'Bump the Node image'))
    tap(row(root(), 'DEMO-102'))
    tap(row(root(), 'notifier'))
    expect(sent(demo)).toEqual(['show reviews', 'show reviews/42', 'show task/DEMO-102', 'show task/DEMO-102/part/8'])
  })

  describe('published rows', () => {
    const border = (n: Node) => value(n.mods.borderColor?.[0])
    const open = (demo: Demo, page: string) => {
      demo.board.page = page
      demo.publish()
    }

    it('copies a review’s id from its menu and lights the review on its page', () => {
      const { root, demo } = boot()
      const copied: unknown[] = []
      demo.clipboard.write = text => copied.push(text) > 0
      const review = () => row(root(), 'Bump the Node image')
      expect(texts(review())).toEqual(expect.arrayContaining(['!1502 web', ' · reviewing']))
      menuItem(review(), 'Copy 42')
      expect(copied).toEqual(['42'])
      expect(sent(demo)).toEqual([])
      open(demo, 'reviews/42')
      expect(border(review())).toBe('#6366F1')
      expect(border(row(root(), 'Reviews'))).toBeNull()
    })

    it('draws every part of a row and opens its route', () => {
      const { root, demo } = boot()
      const backups = () => row(root(), 'Copying the notes')
      expect(texts(backups())).toEqual(['Copying the notes', 'notes to the disk', ' · copying', '12', '2', '40%'])
      expect(walk(backups()).some(x => x.kind === 'Image' && value(x.args[0]) === 'xmark')).toBe(true)
      tap(backups())
      for (const label of ['Open the page', 'Open the docs', 'Run now']) menuItem(backups(), label)
      expect(sent(demo)).toEqual([
        'show patrol/feature/backups',
        'show patrol/feature/backups',
        'open https://docs.example/backups',
        'backups-run',
      ])
      open(demo, 'patrol/feature/backups')
      expect(border(backups())).toBe('#6366F1')
    })

    it('sends the line of an old-shape row unchanged', () => {
      const { root, demo } = boot()
      tap(row(root(), '2 files changed by hand'))
      expect(sent(demo)).toEqual(['show patrol/feature/dotfiles'])
    })

    it('draws the second line a row gains under the same key', () => {
      const { root, demo } = boot()
      const old = { feature: 'dotfiles', tone: 'you', text: 'dirty', command: 'page patrol', key: 'f:dotfiles:#0' }
      demo.board.features = [old]
      demo.publish()
      expect(texts(row(root(), 'dirty'))).toEqual(['dirty'])
      demo.board.features = [{ ...old, status: 'audit' }]
      demo.publish()
      expect(texts(row(root(), 'dirty'))).toEqual(['dirty', '', 'audit'])
    })
  })

  it('opens pages in the Bridge tab while Bridge is on, without the Dock', () => {
    const { root, demo } = boot()
    demo.cmux('surface.send_text', { text: 'bridge tasks' })
    demo.calls.length = 0
    tap(row(root(), 'DEMO-101'))
    expect(sent(demo)).toEqual(['bridge task/DEMO-101'])
  })

  type Published = { key: string; feature: string; entry?: boolean } & Record<string, unknown>
  const published = (demo: Demo): Published[] => {
    const rows = demo.board.features
    return Array.isArray(rows) ? rows : []
  }
  const taskOf = (key: string, tone: string, more: Record<string, unknown> = {}): Published => ({
    feature: 'tasks',
    key: 't:' + key,
    shape: 'task',
    level: 1,
    tone,
    text: key,
    route: 'task/' + key,
    workspace: { stop: key },
    ...more,
  })
  const partOf = (key: string, id: number, text: string, tone: string, more: Record<string, unknown>): Published => ({
    feature: 'tasks',
    key: 'p:' + id,
    shape: 'part',
    level: 1,
    tone,
    text,
    route: `task/${key}/part/${id}`,
    ...more,
  })
  const add = (demo: Demo, ...rows: Published[]) => {
    demo.board.features = [...published(demo), ...rows]
    demo.publish()
  }
  const change = (demo: Demo, key: string, more: Record<string, unknown>) => {
    demo.board.features = published(demo).map(r => (r.key === key ? { ...r, ...more } : r))
    demo.publish()
  }
  const images = (n: Node) =>
    walk(n)
      .filter(x => x.kind === 'Image')
      .map(x => String(value(x.args[0])))
  const textOf = (n: Node, text: string) =>
    must(
      walk(n).find(x => x.kind === 'Text' && value(x.args[0]) === text),
      text,
    )
  const color = (n: Node, text: string) => value(textOf(n, text).mods.color?.[0])

  it('colors a task’s key by its tone and draws no dot', () => {
    const { root, demo } = boot()
    add(demo, taskOf('DEMO-104', 'idle'), taskOf('DEMO-105', 'work'), taskOf('DEMO-106', 'you'))
    const keyColor = (key: string) => color(row(root(), key), key)
    expect(keyColor('DEMO-104')).toBe('secondary')
    expect(keyColor('DEMO-105')).toBe('primary')
    expect(keyColor('DEMO-106')).toBe('#F59E0B')
    expect(walk(row(root(), 'DEMO-104')).some(x => x.kind === 'Circle')).toBe(false)
  })

  it('draws a leader’s signs with their counts after its name, its words at the right and its second line', () => {
    const { root, demo } = boot()
    const right = [
      { text: '2 new', tone: 'you' },
      { text: '3 auto', tone: 'claude' },
    ]
    const signs = [{ kind: 'held', count: 2 }, { kind: 'queued', count: 3 }, { kind: 'bogus' }]
    change(demo, 'l:inspector', { tone: 'fail', signs, right, sub: '#7' })
    const head = row(root(), 'Reviews')
    expect(texts(head)).toEqual(['Reviews', '2', '3', '2 new', '3 auto', '#7'])
    expect(images(head).filter(Boolean)).toEqual(['exclamationmark.triangle', 'tray'])
    expect([color(head, '2 new'), color(head, '3 auto'), color(head, '#7')]).toEqual(['#F59E0B', '#8B5CF6', '#E5484D'])
  })

  it('shows the bell of the workspace a row is bound to, without selecting it on a tap', () => {
    const { root, demo } = boot()
    expect(images(row(root(), 'DEMO-101'))).toEqual(['bell.fill'])
    expect(images(row(root(), 'DEMO-102'))).toEqual([])
    tap(row(root(), 'DEMO-101'))
    expect(demo.calls.map(c => c.method)).not.toContain('workspace.select')
    change(demo, 't:DEMO-101', { workspace: { id: 'W-gone', mode: 'bell', stop: 'DEMO-101' } })
    expect(images(row(root(), 'DEMO-101'))).toEqual([])
  })

  it('marks a stop a row waits for, and an overdue one', () => {
    const { root, demo } = boot()
    const wind = (at: number) => {
      demo.board.sessions = [{ name: 'DEMO-102', kind: 'planner', task: 'DEMO-102', wind: 'stop', wind_at: at * 1000 }]
      demo.publish()
    }
    wind(990)
    expect(images(row(root(), 'DEMO-102'))).toEqual(['hourglass'])
    expect(images(row(root(), 'DEMO-103'))).toEqual([])
    wind(100)
    expect(images(row(root(), 'DEMO-102'))).toEqual(['xmark.octagon'])
  })

  it('leaves no row of a block that is not published, and its chats under Workspaces', () => {
    const { root, demo } = boot()
    demo.board.features = published(demo).filter(r => r.entry || r.feature !== 'tasks')
    demo.board.sessions = [{ name: 'chat-DEMO-102', kind: 'chat', task: 'DEMO-102', workspace: 'W-chat' }]
    demo.publish()
    expect(texts(root())).not.toContain('Tasks')
    expect(texts(root())).not.toContain('DEMO-103')
    expect(texts(root())).toEqual(expect.arrayContaining(['Issues', 'Reviews']))
    expect(texts(find(root(), 'Reorderable'))).toContain('chat')
  })

  const labels = (n: Node) =>
    walk(n)
      .filter(x => x.kind === 'Button')
      .map(x => String(value(x.args[0])).replace(/^[^A-Za-z]+/, ''))

  it('offers no command in a published row’s menu while patrol updates', () => {
    const { root, demo } = boot()
    expect(labels(row(root(), 'Reviews'))).toEqual(['Stop intake'])
    expect(labels(row(root(), 'Copying the notes'))).toContain('Run now')
    for (const state of ['queued', 'running']) {
      demo.board.actions = { reload: { state } }
      demo.publish()
      expect(labels(row(root(), 'Reviews'))).toEqual([])
      expect(labels(row(root(), 'Copying the notes'))).toEqual(['Copy the path', 'Open the page', 'Open the docs'])
    }
  })

  it('sends the intake command of a leader row’s menu', () => {
    const { root, demo } = boot()
    menuItem(row(root(), 'Reviews'), 'Stop intake')
    expect(sent(demo)).toEqual(['intake inspector off'])
    expect(labels(row(root(), 'Reviews'))).toEqual(['Start intake'])
  })

  it('copies a task’s key and opens it in Jira from its menu', () => {
    const { root, demo } = boot()
    const copied: unknown[] = []
    demo.clipboard.write = text => copied.push(text) > 0
    expect(labels(row(root(), 'DEMO-103'))).toEqual(['Copy DEMO-103', 'Open in Jira'])
    menuItem(row(root(), 'DEMO-103'), 'Copy DEMO-103')
    expect(copied).toEqual(['DEMO-103'])
    expect(sent(demo)).toEqual([])
    menuItem(row(root(), 'DEMO-103'), 'Open in Jira')
    expect(sent(demo)).toEqual(['open https://jira.example/browse/DEMO-103'])
  })

  it('draws no help tip anywhere in the sidebar', () => {
    const { root, demo } = boot()
    demo.board.stale = true
    demo.board.garage = [{ kind: 'fix', n: 1 }]
    demo.publish()
    const nodes = walk(root())
    expect(nodes.length).toBeGreaterThan(50)
    expect(nodes.filter(x => x.mods.help !== undefined)).toEqual([])
  })

  it('writes no stage, stopped or in-chat word on a task row', () => {
    const { root } = boot()
    expect(texts(row(root(), 'DEMO-103'))).toEqual(['DEMO-103'])
    expect(texts(row(root(), 'DEMO-102'))).toEqual(['DEMO-102'])
  })

  it('stacks a task row’s words at its right', () => {
    const { root, demo } = boot()
    const right = [
      { text: 'asks you', tone: 'you' },
      { text: 'ready for prod', tone: 'you' },
    ]
    add(demo, taskOf('DEMO-104', 'you', { right }))
    const task = row(root(), 'DEMO-104')
    expect(texts(task)).toEqual(['DEMO-104', 'asks you', 'ready for prod'])
    const stack = walk(task).filter(x => x.kind === 'VStack' && texts(x).includes('asks you'))
    expect(stack.map(texts)).toEqual([['asks you', 'ready for prod']])
  })

  it('draws a part’s step and what blocks it in one line of the part’s tone, its name semibold while its page is open', () => {
    const { root, demo } = boot()
    add(
      demo,
      taskOf('DEMO-104', 'work'),
      partOf('DEMO-104', 31, 'stuck', 'fail', { status: 'test' }),
      partOf('DEMO-104', 32, 'waiting', 'team', { status: 'team-review' }),
      partOf('DEMO-104', 34, 'merging', 'done', { status: 'awaits merge', sub: 'no approval · 4 open threads' }),
    )
    expect(texts(row(root(), 'merging'))).toEqual(['↳', 'merging', 'awaits merge · no approval · 4 open threads'])
    expect(color(row(root(), 'waiting'), 'team-review')).toBe('#14B8A6')
    expect(color(row(root(), 'stuck'), 'test')).toBe('#E5484D')
    const weight = () => value(textOf(row(root(), 'stuck'), 'stuck').mods.weight?.[0])
    expect(weight()).toBe('regular')
    demo.board.page = 'task/DEMO-104/part/31'
    demo.publish()
    expect(weight()).toBe('semibold')
    expect(value(row(root(), 'DEMO-104').mods.borderColor?.[0])).toBe('#6366F1')
    expect(row(root(), 'stuck').mods.borderColor).toBeUndefined()
  })

  it('keeps a task’s chat out of the Chats rows', () => {
    const { root, demo } = boot()
    const sessions = demo.board.sessions
    demo.board.sessions = [
      ...(Array.isArray(sessions) ? sessions : []),
      { name: 'chat-DEMO-101', kind: 'chat', task: 'DEMO-101', workspace: 'W-chat' },
    ]
    demo.publish()
    const titles = texts(root()).filter(t => t === 'How does the search index work?')
    expect(titles).toHaveLength(1)
  })

  it('selects a workspace row', () => {
    const { root, demo } = boot()
    tap(row(root(), 'DEMO-102 shop/gateway'))
    expect(demo.calls[0]).toEqual({ method: 'workspace.select', params: { workspace_id: 'W-tree' } })
  })

  it('shows a selected workspace’s tabs inside its row, not as drag rows', () => {
    const { root } = boot()
    tap(row(root(), 'DEMO-102 shop/gateway'))
    const items = value(field(find(root(), 'Reorderable').args[0], 'items'))
    expect(Array.isArray(items) && items.every(it => field(it, 'type') === 'workspace')).toBe(true)
    expect(texts(row(root(), 'make test'))).toContain('make test')
  })

  it('opens a part in a terminal from its menu', () => {
    const { root, demo } = boot()
    tap(row(root(), 'DEMO-102'))
    menuItem(row(root(), 'gateway'), 'Open in a terminal')
    expect(sent(demo)).toContain('console DEMO-102 shop/gateway DEMO-102')
  })

  it('reorders workspaces by drag', () => {
    const { root, demo } = boot()
    call(field(find(root(), 'Reorderable').args[0], 'onMove'), 'W-term', 0)
    const moved = must(
      demo.calls.find(c => c.method === 'workspace.reorder_many'),
      'reorder',
    )
    expect(JSON.parse(String(moved.params.workspace_ids))).toEqual([
      'W-patrol',
      'W-term',
      'W-planner',
      'W-tree',
      'W-chat',
      'W-browser',
    ])
  })

  it('groups, collapses and ungroups workspaces through cmux alone', () => {
    const { root, demo } = boot()
    demo.cmux('workspace.create', { cwd: '/demo/x', title: 'scratch' })
    menuItem(row(root(), 'DEMO-102 shop/gateway'), 'New group')
    submit(root(), ' Builds ')
    expect(texts(root())).toContain('Builds')
    menuItem(row(root(), 'scratch'), 'Move to Builds')
    const chevron = (name: string) =>
      must(
        walk(root()).find(x => x.kind === 'Image' && value(x.args[0]) === name),
        name,
      )
    expect(texts(root()).indexOf('scratch')).toBeGreaterThan(texts(root()).indexOf('Builds'))

    tap(chevron('chevron.down'))
    expect(texts(root())).toContain('Builds')
    expect(texts(root())).not.toContain('scratch')
    tap(chevron('chevron.right'))
    expect(texts(root())).toContain('scratch')

    menuItem(row(root(), 'scratch'), 'Ungroup')
    expect(demo.calls.map(c => c.method)).toEqual([
      'workspace.create',
      'workspace.group.create',
      'workspace.group.add',
      'workspace.group.collapse',
      'workspace.group.expand',
      'workspace.group.remove',
    ])
    expect(demo.calls[1].params).toEqual({ name: 'Builds', child_workspace_ids: '["W-tree"]' })
  })

  it('renames a workspace in place', () => {
    const { root, demo } = boot()
    menuItem(row(root(), 'DEMO-102 shop/gateway'), 'Rename')
    submit(root(), ' gateway tests ')
    expect(demo.calls.at(-1)).toEqual({
      method: 'workspace.action',
      params: { action: 'rename', workspace_id: 'W-tree', title: 'gateway tests' },
    })
    expect(walk(root()).some(x => x.kind === 'TextField')).toBe(false)
  })

  it('creates a workspace in the checkout from +', () => {
    const { root, demo } = boot()
    tap(find(root(), 'Image', 'plus'))
    expect(demo.calls.at(-1)).toEqual({ method: 'workspace.create', params: { cwd: '', focus: true } })
    expect(walk(root()).some(x => x.kind === 'TextField')).toBe(false)
  })

  it('closes a tab from its hover button', () => {
    const { root, demo } = boot()
    tap(row(root(), 'DEMO-102 shop/gateway'))
    tap(find(row(root(), 'make test'), 'Image', 'xmark'))
    expect(demo.calls.at(-1)).toEqual({ method: 'surface.close', params: { surface_id: 'S-tree2' } })
    expect(texts(root()).some(t => t.includes('make test'))).toBe(false)
  })

  it('lights a page row with a border and a tapped workspace row with the fill only', () => {
    const { root } = boot()
    const foreman = row(root(), 'Tasks')
    expect(value(foreman.mods.borderColor?.[0])).toBeTruthy()
    expect(foreman.mods.background).toBeUndefined()
    tap(row(root(), 'DEMO-102 shop/gateway'))
    const ws = row(root(), 'DEMO-102 shop/gateway')
    expect(value(ws.mods.background?.[0])).toBe('#7f7f7f3d')
    expect(value(ws.mods.borderColor?.[0])).toBeNull()
    expect(value(row(root(), 'Tasks').mods.borderColor?.[0])).toBe('#6366F1')
  })

  const FILL = '#7f7f7f3d'
  const filled = (r: Node) => walk(r).filter(x => value(x.mods.background?.[0]) === FILL)
  const edged = (r: Node) => walk(r).filter(x => Boolean(value(x.mods.borderColor?.[0])))
  const edge = (n: Node) => value(n.mods.borderColor?.[0])
  const fill = (n: Node) => value(n.mods.background?.[0])
  const patrolRow = (r: Node) =>
    must(
      walk(r).find(
        x =>
          x.kind === 'HStack' && x.mods.borderColor && walk(x).some(k => k.kind === 'Text' && k.args[0] === 'patrol'),
      ),
      'patrol row',
    )
  const patrolTap = (r: Node) =>
    must(
      walk(r).find(x => x.mods.onTap && x.kids().some(k => k.kind === 'Text' && k.args[0] === 'patrol')),
      'patrol tap',
    )

  it('lights the patrol terminal and the open page together', () => {
    const { root, demo } = boot()
    tap(patrolTap(root()))
    demo.board.page = 'issues'
    demo.publish()
    demo.cmux('workspace.select', { workspace_id: 'W-patrol' })
    const p = patrolRow(root())
    expect(p.mods.background).toBeUndefined()
    expect(edge(p)).toBeNull()
    expect(fill(row(root(), 'app'))).toBe(FILL)
    const steward = row(root(), 'Issues')
    expect(steward.mods.background).toBeUndefined()
    expect(edge(steward)).toBe('#6366F1')
    expect(filled(root())).toHaveLength(1)
    expect(edged(root())).toHaveLength(1)
  })

  it('lights the page the Bridge tab reports while the Dock is closed', () => {
    const { root, demo } = boot()
    demo.cmux('surface.send_text', { text: 'bridge reviews' })
    expect(edge(row(root(), 'Reviews'))).toBe('#6366F1')
    demo.board.bridge_tab = false
    demo.publish()
    expect(edge(row(root(), 'Reviews'))).toBeNull()
  })

  it('moves only the border when another page opens and only the fill when another workspace is selected', () => {
    const { root, demo } = boot()
    tap(row(root(), 'DEMO-102 shop/gateway'))
    demo.board.page = 'reviews'
    demo.publish()
    const ws = row(root(), 'DEMO-102 shop/gateway')
    expect(fill(ws)).toBe(FILL)
    expect(edge(ws)).toBeNull()
    expect(edge(row(root(), 'Reviews'))).toBe('#6366F1')
    demo.board.page = 'issues'
    demo.publish()
    expect(fill(row(root(), 'DEMO-102 shop/gateway'))).toBe(FILL)
    expect(edge(row(root(), 'Reviews'))).toBeNull()
    expect(edge(row(root(), 'Issues'))).toBe('#6366F1')
    demo.cmux('workspace.select', { workspace_id: 'W-term' })
    demo.publish()
    expect(fill(row(root(), 'DEMO-102 shop/gateway'))).toBeNull()
    expect(filled(root())).toHaveLength(1)
    expect(edge(row(root(), 'Issues'))).toBe('#6366F1')
  })

  it('shows the fill on the app row and the border on the patrol row when the Patrol page is open', () => {
    const { root, demo } = boot()
    tap(patrolTap(root()))
    demo.board.page = 'patrol'
    demo.publish()
    demo.cmux('workspace.select', { workspace_id: 'W-patrol' })
    const p = patrolRow(root())
    expect(p.mods.background).toBeUndefined()
    expect(edge(p)).toBe('#6366F1')
    expect(fill(row(root(), 'app'))).toBe(FILL)
    expect(filled(root())).toHaveLength(1)
  })

  describe('patrol’s workspaces', () => {
    const die = (demo: Demo) => {
      demo.board.beat = 100
      demo.publish()
    }
    const nested = (r: Node) => {
      const all = texts(r.kids()[0])
      return all.filter((_, i) => all[i - 1] === '↳')
    }
    const listed = (r: Node) => {
      const items = value(field(find(r, 'Reorderable').args[0], 'items'))
      return Array.isArray(items) ? items.map(it => field(it, 'id')) : []
    }
    const selects = (demo: Demo) =>
      demo.calls.filter(c => c.method === 'workspace.select').map(c => c.params.workspace_id)
    const closes = (demo: Demo) =>
      demo.calls.filter(c => c.method === 'workspace.close').map(c => c.params.workspace_id)
    const focuses = (demo: Demo) => demo.calls.filter(c => c.method === 'surface.focus').map(c => c.params.surface_id)
    const toBridge = (demo: Demo, route = 'tasks') => {
      demo.cmux('surface.send_text', { text: 'bridge ' + route })
      demo.calls.length = 0
    }

    it('nests them under the patrol row, not under Workspaces', () => {
      const { root, demo } = boot()
      expect(nested(root())).toEqual(['app', 'browser'])
      toBridge(demo)
      demo.cmux('workspace.create', { cwd: '/demo/x', title: 'patrol browser' })
      expect(nested(root())).toEqual(['app', 'browser', 'browser'])
      expect(listed(root())).toEqual(['W-planner', 'W-term', 'W-tree'])
    })

    it('keeps a row for each when patrol is dead', () => {
      const { root, demo } = boot()
      toBridge(demo)
      die(demo)
      expect(nested(root())).toEqual(['app', 'browser'])
      expect(listed(root())).toEqual(['W-planner', 'W-term', 'W-tree', 'W-chat'])
    })

    it('opens the Patrol page without switching workspace', () => {
      const { root, demo } = boot()
      tap(patrolTap(root()))
      expect(sent(demo)).toEqual(['show patrol'])
      toBridge(demo)
      tap(patrolTap(root()))
      expect(sent(demo)).toEqual(['bridge patrol'])
      expect(selects(demo)).toEqual([])
    })

    it('switches between Lookout and Bridge on the page on screen from the menu', () => {
      const { root, demo } = boot()
      demo.board.page = 'reviews'
      demo.publish()
      menuItem(root(), 'Switch to Bridge')
      expect(sent(demo)).toEqual(['bridge reviews'])
      demo.calls.length = 0
      menuItem(root(), 'Switch to Lookout')
      expect(sent(demo)).toEqual(['lookout reviews'])
      expect(demo.board.no_dock_page).toBe(false)
    })

    it('names where the patrol row’s button leads in all four states', () => {
      const { root, demo } = boot()
      // The row's button and the menu's switch item, each with what a click sends.
      const state = () => {
        const button = must(
          walk(patrolRow(root())).find(
            x => x.kind === 'Image' && ['macwindow', 'sidebar.right'].includes(String(value(x.args[0]))),
          ),
          'button',
        )
        const items = walk(root()).filter(x => x.kind === 'Button')
        const item = must(
          items.find(x => /Switch to|Show Bridge/.test(String(value(x.args[0])))),
          'switch item',
        )
        const sends = (run: () => unknown) => {
          demo.calls.length = 0
          run()
          return sent(demo)
        }
        expect(button.mods.showOnHover).toBeUndefined()
        return {
          icon: value(button.args[0]),
          item: String(value(item.args[0])).replace(/^\S+\s+/, ''),
          hide: items.some(x => String(value(x.args[0])).includes('Hide the Dock')),
          click: sends(() => tap(button)),
          menu: sends(() => call(item.args[1])),
        }
      }
      demo.fail('surface.send_text') // so a click leaves the state as it was
      demo.board.page = 'issues/issue/7#issue-diff'
      demo.publish()
      const route = 'issues/issue/7%23issue-diff'
      expect(state()).toEqual({
        icon: 'macwindow',
        item: 'Switch to Bridge',
        hide: true,
        click: ['bridge ' + route],
        menu: ['bridge ' + route],
      })

      demo.board.no_dock_page = true
      demo.publish()
      expect(state()).toEqual({
        icon: 'sidebar.right',
        item: 'Switch to Bridge',
        hide: false,
        click: ['show patrol', 'panel dock'],
        menu: ['bridge ' + route],
      })

      Object.assign(demo.board, { bridge_tab: true, bridge_surface: 'S-bridge' })
      demo.publish()
      demo.cmux('workspace.select', { workspace_id: 'W-patrol' })
      demo.cmux('surface.focus', { workspace_id: 'W-patrol', surface_id: 'S-bridge' })
      expect(state()).toEqual({
        icon: 'sidebar.right',
        item: 'Switch to Lookout',
        hide: false,
        click: ['lookout ' + route],
        menu: ['lookout ' + route],
      })

      const away = { icon: 'macwindow', item: 'Show Bridge', hide: false, click: ['bridge'], menu: ['bridge'] }
      demo.cmux('surface.focus', { workspace_id: 'W-patrol', surface_id: 'S-patrol' })
      expect(state()).toEqual(away)
      demo.cmux('surface.focus', { workspace_id: 'W-patrol', surface_id: 'S-bridge' })
      demo.cmux('workspace.select', { workspace_id: 'W-term' })
      expect(state()).toEqual(away)

      demo.board.no_dock_page = false
      demo.publish()
      demo.calls.length = 0
      menuItem(root(), 'Hide the Dock')
      expect(sent(demo)).toEqual(['panel hide'])
    })

    it('selects each workspace from its row', () => {
      const { root, demo } = boot()
      tap(row(root(), 'app'))
      expect(selects(demo)).toEqual(['W-patrol'])
      expect(focuses(demo)).toEqual(['S-patrol'])
      expect(sent(demo)).toEqual(['show patrol'])
      tap(row(root(), 'browser'))
      expect(selects(demo)).toEqual(['W-patrol', 'W-browser'])
      expect(focuses(demo)).toEqual(['S-patrol'])
      expect(fill(row(root(), 'browser'))).toBe(FILL)

      toBridge(demo, 'reviews/42')
      tap(row(root(), 'app'))
      expect(sent(demo)).toEqual([])
      expect(selects(demo)).toEqual(['W-patrol'])
    })

    it('opens an agent chat’s terminal in its own workspace from Bridge', () => {
      const { root, demo } = boot()
      demo.board.sessions = [{ name: 'chat-agent-designer', kind: 'chat', workspace: 'W-chat', surface: 'S-chat' }]
      demo.publish()
      toBridge(demo)
      tap(row(root(), 'designer'))
      expect(selects(demo)).toEqual(['W-chat'])
      expect(focuses(demo)).toEqual(['S-chat'])
      expect(sent(demo)).toEqual([])
      expect(images(row(root(), 'designer'))).not.toContain('hourglass')
    })

    it('opens a published, Workspaces or tab row’s terminal in its own workspace from Bridge', () => {
      const { root, demo } = boot()
      const planner = { id: 'W-planner', surface: 'S-planner' }
      const taps = (text: string, inside = root()) => {
        demo.calls.length = 0
        tap(row(inside, text))
        return { sent: sent(demo), selects: selects(demo), focuses: focuses(demo) }
      }
      const opens = (workspace: string, surface: string) => ({ sent: [], selects: [workspace], focuses: [surface] })
      demo.board.features = [taskOf('DEMO-101', 'you', { workspace: { ...planner, mode: 'row' } })]
      demo.publish()
      toBridge(demo)
      expect(taps('DEMO-101')).toEqual(opens('W-planner', 'S-planner'))
      expect(taps('How does the search index work?')).toEqual(opens('W-chat', 'S-chat'))
      expect(taps('DEMO-102 shop/gateway')).toEqual(opens('W-tree', 'S-tree1'))
      expect(taps('fix the retry test')).toEqual(opens('W-tree', 'S-tree1'))

      demo.board.features = [taskOf('DEMO-101', 'you', { workspace: { ...planner, mode: 'bell' } })]
      demo.publish()
      expect(taps('DEMO-101', find(root(), 'Reorderable'))).toEqual(opens('W-planner', 'S-planner'))
    })

    // Puts the chats, each on the tab of its name, beside patrol in its workspace.
    const beside = (demo: Demo, chats: Record<string, string>) => {
      const names = Object.keys(chats)
      demo.board.sessions = names.map(name => ({ name, kind: 'chat', workspace: 'W-patrol', surface: 'S-' + name }))
      demo.publish()
      const own = must(
        demo.data.workspaces().find(w => w.id === 'W-patrol'),
        'patrol workspace',
      )
      Object.assign(own, {
        unread: 1,
        tabs: ['patrol', ...names].map(name => ({ surfaceId: 'S-' + name, title: name, type: 'terminal' })),
        agents: names.map(name => ({ status: chats[name], surfaceId: 'S-' + name, title: 'about ' + name })),
      })
    }

    it('opens a moved chat’s own tab in Lookout', () => {
      const { root, demo } = boot()
      beside(demo, { 'chat-1': 'needs_input', 'chat-2': 'idle' })
      expect(images(row(root(), 'about chat-1'))).toContain('bell.fill')
      expect(images(row(root(), 'about chat-2'))).not.toContain('bell.fill')
      demo.fail('surface.send_text') // a sent `show` would publish patrol's workspace anew, without the chats
      tap(row(root(), 'about chat-1'))
      tap(row(root(), 'about chat-2'))
      expect(selects(demo)).toEqual(['W-patrol', 'W-patrol'])
      expect(focuses(demo)).toEqual(['S-chat-1', 'S-chat-2'])
    })

    it('starts patrol without closing the chats in its old workspace', () => {
      const start = (status: string) => {
        const { root, demo } = boot()
        demo.board.beat = 100
        beside(demo, { 'chat-1': status })
        tap(find(root(), 'Image', 'power'))
        expect(demo.calls.at(-1)?.method).toBe('workspace.create')
        return {
          closes: closes(demo),
          tabs: demo.calls.filter(c => c.method === 'surface.close').map(c => c.params),
          demo,
        }
      }
      const live = start('idle')
      expect(live.closes).toEqual([])
      expect(live.tabs).toEqual([{ surface_id: 'S-patrol' }])
      expect(live.demo.data.workspaces().find(w => w.id === 'W-patrol')).toMatchObject({
        title: 'chats',
        description: '',
      })
      expect(start('ended').closes).toEqual(['W-patrol'])
    })

    it('closes browser from the hover button', () => {
      const { root, demo } = boot()
      const close = (label: string) => tap(find(row(root(), label), 'Image', 'xmark'))
      expect(walk(row(root(), 'app')).some(x => x.kind === 'Image' && x.args[0] === 'xmark')).toBe(false)
      close('browser')
      expect(closes(demo)).toEqual(['W-browser'])
      expect(nested(root())).toEqual(['app'])
    })
  })

  it('lights a selected chat with the fill and the foreman with the border', () => {
    const { root, demo } = boot()
    tap(row(root(), 'How does the search index work?'))
    demo.board.page = 'chats'
    demo.publish()
    const chat = row(root(), 'How does the search index work?')
    expect(fill(chat)).toBe(FILL)
    expect(chat.mods.borderColor).toBeUndefined()
    const foreman = row(root(), 'Tasks')
    expect(foreman.mods.background).toBeUndefined()
    expect(edge(foreman)).toBe('#6366F1')
  })

  describe('research chat', () => {
    const open = (demo: Demo, task = 'DEMO-102') => {
      demo.board.sessions = [
        { name: 'chat-' + task, kind: 'chat', task, workspace: 'W-chat' },
        { name: 'DEMO-101', kind: 'planner', task: 'DEMO-101', workspace: 'W-planner' },
      ]
      const chat = {
        feature: 'tasks',
        key: 'x:chat-' + task,
        level: 1,
        text: 'Research chat',
        route: 'task/' + task,
        workspace: { id: 'W-chat', mode: 'row' },
      }
      demo.board.features = published(demo).flatMap(r => (r.key === 't:' + task ? [r, chat] : [r]))
      demo.publish()
    }
    const inWorkspaces = (r: Node) => texts(find(r, 'Reorderable'))

    it('shows as a sub-row directly under its task row, not under Workspaces', () => {
      const { root, demo } = boot()
      open(demo)
      const all = texts(root())
      const at = all.indexOf('Research chat')
      expect(all[at - 1]).toBe('↳')
      expect(all.slice(0, at).includes('DEMO-102')).toBe(true)
      expect(all[at - 2]).toBe('DEMO-102')
      expect(all.slice(at + 1).includes('DEMO-103')).toBe(true)
      expect(inWorkspaces(root())).not.toContain('chat')
    })

    it('selects its workspace and focuses its terminal on tap, then has the fill', () => {
      const { root, demo } = boot()
      open(demo)
      expect(fill(row(root(), 'Research chat'))).toBeNull()
      tap(row(root(), 'Research chat'))
      expect(demo.calls).toEqual([
        { method: 'workspace.select', params: { workspace_id: 'W-chat' } },
        { method: 'surface.focus', params: { workspace_id: 'W-chat', surface_id: 'S-chat' } },
        { method: 'surface.send_text', params: expect.objectContaining({ text: 'show task/DEMO-102\r' }) },
      ])
      expect(fill(row(root(), 'Research chat'))).toBe(FILL)
    })

    it('shows the bell while it waits for you', () => {
      const { root, demo } = boot()
      open(demo)
      const bells = () =>
        walk(row(root(), 'Research chat')).filter(x => x.kind === 'Image' && x.args[0] === 'bell.fill')
      expect(bells()).toHaveLength(0)
      const chat = must(
        demo.data.workspaces().find(w => w.id === 'W-chat'),
        'chat workspace',
      )
      must(chat.agents?.[0], 'agent').status = 'needs_input'
      demo.publish()
      expect(bells()).toHaveLength(1)
    })

    it('falls back to a Workspaces row when its task has no row', () => {
      const { root, demo } = boot()
      open(demo, 'DEMO-999')
      expect(texts(root())).not.toContain('Research chat')
      expect(inWorkspaces(root())).toContain('chat')
    })
  })

  it('keeps the fill and shows no settled border with no Dock page', () => {
    const { root, demo } = boot()
    demo.board.no_dock_page = true
    demo.publish()
    expect(filled(root())).toHaveLength(1)
    expect(edged(root())).toHaveLength(0)
  })

  it('shows a tapped page row pale with no Dock page', () => {
    const { root, demo } = boot()
    const settled = edge(row(root(), 'Tasks'))
    demo.board.no_dock_page = true
    demo.publish()
    tap(row(root(), 'Tasks'))
    demo.board.no_dock_page = true
    demo.publish()
    const pale = edge(row(root(), 'Tasks'))
    expect(pale).toBeTruthy()
    expect(pale).not.toBe(settled)
    expect(filled(root())).toHaveLength(1)
  })

  it('keeps the solid border of a tapped open page after a workspace switch', () => {
    const { root, demo } = boot()
    const settled = edge(row(root(), 'Tasks'))
    tap(row(root(), 'Tasks'))
    expect(edge(row(root(), 'Tasks'))).toBe(settled)
    demo.cmux('workspace.select', { workspace_id: 'W-term' })
    demo.publish()
    expect(edge(row(root(), 'Tasks'))).toBe(settled)
  })

  it('shows a tapped page row in the interim style until the page opens', () => {
    const { root, demo } = boot()
    const settled = value(row(root(), 'Tasks').mods.borderColor?.[0])
    tap(row(root(), 'DEMO-102'))
    demo.board.page = 'tasks'
    demo.publish()
    const interim = value(row(root(), 'DEMO-102').mods.borderColor?.[0])
    expect(interim).toBeTruthy()
    expect(interim).not.toBe(settled)
    demo.board.page = 'task/DEMO-102'
    demo.publish()
    expect(value(row(root(), 'DEMO-102').mods.borderColor?.[0])).toBe(settled)
  })

  it('keeps the Workspaces header a plain label with its + button', () => {
    const { root } = boot()
    const header = must(
      walk(root()).find(
        x => x.kind === 'HStack' && x.kids().some(k => k.kind === 'Text' && k.args[0] === 'Workspaces'),
      ),
      'Workspaces header',
    )
    for (const mod of ['borderColor', 'background', 'cursor', 'onTap']) expect(header.mods[mod]).toBeUndefined()
    expect(header.kids().some(k => k.mods.onTap)).toBe(true)
  })

  const lines = (r: Node) => {
    const kinds = r
      .kids()
      .map(k => (k.kind === 'Divider' || (k.kind === 'ForEach' && k.kids()[0]?.kind === 'Divider') ? 'divider' : k))
    return { kinds, dividers: kinds.flatMap((k, i) => (k === 'divider' ? [i] : [])) }
  }
  const holds = (k: Node | string | undefined, text: string) => isNode(k) && texts(k).includes(text)

  it('separates the page rows from the Workspaces block with a divider', () => {
    const { root } = boot()
    const { kinds, dividers } = lines(root())
    expect(dividers).toHaveLength(2)
    expect(holds(kinds[dividers[1] + 1], 'Workspaces')).toBe(true)
    expect(holds(kinds[dividers[1] - 4], 'Tasks')).toBe(true)
  })

  it('sets the Chats block apart from the page rows, below a divider', () => {
    const { root } = boot()
    const { kinds, dividers } = lines(root())
    const chats = kinds[dividers[1] - 3]
    expect(holds(chats, 'Chats')).toBe(true)
    expect(holds(chats, 'How does the search index work?')).toBe(true)
    expect(holds(kinds[dividers[1] - 4], 'Chats')).toBe(false)
    expect(holds(kinds[dividers[1] - 4], 'How does the search index work?')).toBe(false)
    expect(holds(kinds[dividers[1] - 2], 'Features')).toBe(true)
  })

  it('keeps one line above the Workspaces header when patrol is off', () => {
    const { root, demo } = boot()
    demo.board.beat = 100
    demo.publish()
    const { kinds, dividers } = lines(root())
    expect(dividers).toHaveLength(1)
    expect(holds(kinds[dividers[0] + 1], 'Workspaces')).toBe(true)
  })

  describe('patrol row on a stale build', () => {
    const state = (reload: string | null, beat?: number) => {
      const { root, demo } = boot()
      demo.board.stale = true
      if (reload) demo.board.actions = { reload: { at: 999, state: reload } }
      if (beat !== undefined) demo.board.beat = beat
      demo.publish()
      const has = (kind: string, arg: string) => walk(root()).some(x => x.kind === kind && x.args[0] === arg)
      const reloadItem = () =>
        walk(root()).some(x => x.kind === 'Button' && /Update patrol|Restart patrol/.test(String(value(x.args[0]))))
      return { has, reloadItem }
    }

    it('offers the update button before a reload', () => {
      const s = state(null)
      expect(s.has('Image', 'arrow.clockwise')).toBe(true)
      expect(s.has('Image', 'hourglass')).toBe(false)
      expect(s.reloadItem()).toBe(true)
    })

    it.each(['queued', 'running'])('keeps the hourglass while the reload is %s', reload => {
      const s = state(reload)
      expect(s.has('Image', 'hourglass')).toBe(true)
      expect(s.has('Image', 'arrow.clockwise')).toBe(false)
      expect(s.reloadItem()).toBe(false)
    })

    it.each(['failed', 'done'])('brings the update button back when the reload is %s', reload => {
      const s = state(reload)
      expect(s.has('Image', 'hourglass')).toBe(false)
      expect(s.has('Image', 'arrow.clockwise')).toBe(true)
      expect(s.reloadItem()).toBe(true)
    })

    it('shows the start button, not an endless hourglass, when patrol stops beating', () => {
      const s = state('running', 100)
      expect(s.has('Image', 'hourglass')).toBe(false)
      expect(s.has('Image', 'power')).toBe(true)
    })

    it('calls patrol dead three beats after the last one', () => {
      const dead = state('running', 890)
      expect(dead.has('Image', 'power')).toBe(true)
      expect(dead.has('Image', 'hourglass')).toBe(false)
      const live = state('running', 910)
      expect(live.has('Image', 'power')).toBe(false)
      expect(live.has('Image', 'hourglass')).toBe(true)
    })
  })

  it('does nothing on Start while starting and starts again after 180 s without a board', () => {
    let t = 1000
    const { root, demo } = boot(() => t)
    demo.cmux('workspace.close', { workspace_id: 'W-patrol' })
    const has = (kind: string, arg: string) => walk(root()).some(x => x.kind === kind && x.args[0] === arg)
    const creates = () => demo.calls.filter(c => c.method === 'workspace.create').length
    const startItem = () =>
      walk(root()).some(x => x.kind === 'Button' && String(value(x.args[0])).includes('Start patrol'))

    tap(find(root(), 'Image', 'power'))
    expect(creates()).toBe(1)
    expect(has('Image', 'power')).toBe(false)
    expect(has('Image', 'hourglass')).toBe(true)
    expect(startItem()).toBe(false)

    t = 1179
    expect(has('Image', 'hourglass')).toBe(true)
    expect(creates()).toBe(1)

    t = 1181
    expect(has('Image', 'power')).toBe(true)
    tap(find(root(), 'Image', 'power'))
    expect(creates()).toBe(2)
  })

  describe('Garage on the patrol row', () => {
    const YOU = '#F59E0B'
    const DONE = '#22C55E'
    const ISSUE = '#818cf8'
    const garage = (board: Record<string, unknown>, rows?: { kind: string; n: number }[]) => {
      const { root, demo } = boot()
      Object.assign(demo.board, board, rows && { garage: rows })
      demo.publish()
      const p = patrolRow(root())
      const dot = must(
        walk(p).find(x => x.kind === 'Circle'),
        'patrol dot',
      )
      const mark = (icon: string) => walk(p).find(x => x.kind === 'Image' && x.args[0] === icon)
      return { root, p, dotColor: value(dot.mods.fill?.[0]), mark }
    }

    it('shows the group as a mark with its count, no line under patrol and no cause text', () => {
      const g = garage({ cause: 'check work-net: dial tcp', causes: 1 }, [{ kind: 'fix', n: 1 }])
      const wrench = must(g.mark('wrench'), 'wrench mark')
      expect(value(wrench.mods.color?.[0])).toBe(YOU)
      expect(texts(g.p)).toContain('1')
      expect(g.dotColor).toBe(YOU)
      expect(texts(g.root()).some(t => t.includes('dial tcp'))).toBe(false)
    })

    it('colors the dot by the senior group and draws no mark for fine', () => {
      const senior = garage({}, [
        { kind: 'fix', n: 2 },
        { kind: 'issue', n: 1 },
      ])
      expect(senior.dotColor).toBe(ISSUE)
      expect(senior.mark('ladybug')).toBeDefined()

      const fine = garage({}, [{ kind: 'fine', n: 3 }])
      expect(fine.dotColor).toBe(DONE)
      expect(['gearshape', 'tray', 'ladybug', 'wrench'].some(icon => fine.mark(icon))).toBe(false)
    })

    it('draws no mark without a garage', () => {
      const g = garage({})
      expect(['gearshape', 'tray', 'ladybug', 'wrench'].some(icon => g.mark(icon))).toBe(false)
      expect(g.dotColor).toBe(DONE)
    })
  })

  describe('errors', () => {
    const errors = (demo: Demo) => sent(demo).filter(line => line.startsWith('error '))

    it('reports a bad board once', () => {
      const { root, demo } = boot()
      demo.corrupt()
      texts(root())
      root()
      expect(errors(demo)).toHaveLength(1)
      expect(errors(demo)[0]).toMatch(/^error board bad board: \S/)

      texts(root())
      root()
      expect(errors(demo)).toHaveLength(1)
    })

    it('reports a failed cmux call once', () => {
      const { root, demo } = boot()
      demo.fail('workspace.select')
      tap(row(root(), 'DEMO-102 shop/gateway'))
      expect(errors(demo)).toEqual(['error cmux workspace.select: demo: workspace.select'])
      expect(demo.calls.map(c => c.method)).toContain('surface.focus')

      tap(row(root(), 'DEMO-102 shop/gateway'))
      expect(errors(demo)).toHaveLength(1)
    })

    it('shows a failed send as a notice without reporting it', () => {
      const { root, demo } = boot()
      demo.fail('surface.send_text')
      tap(row(root(), 'DEMO-102'))
      expect(errors(demo)).toEqual([])
      expect(texts(root())).toContain('could not send · show task/DEMO-102')
    })
  })

  it('closes a workspace from its hover button at once', () => {
    const { root, demo } = boot()
    tap(find(row(root(), 'DEMO-102 shop/gateway'), 'Image', 'xmark'))
    expect(demo.calls.at(-1)).toEqual({ method: 'workspace.close', params: { workspace_id: 'W-tree', force: true } })
    expect(texts(root()).some(t => t.includes('DEMO-102 shop/gateway'))).toBe(false)
  })
})
