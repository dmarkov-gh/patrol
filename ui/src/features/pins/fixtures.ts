import type { PinBody, PinGauge, PinPart, PinRun } from '../../sdk'
import type { PinSpan, PinView } from './board'

const LONG = 'A pinned page whose title runs far past the width of one half of the block and must be cut'

const s = (cols: PinSpan['cols'], rows: PinSpan['rows']): PinSpan => ({ cols, rows })

const LARGE = [s(1, 1), s(2, 1), s(2, 2)]
const WIDE = [s(2, 1), s(4, 1)]
const ACCOUNT_SIZES = [s(2, 1), s(4, 1), s(4, 2)]
const OWN_SIZES = [s(1, 1), s(2, 1), s(4, 1)]

const line = (...spans: PinRun[]): PinPart => ({ kind: 'line', spans })
const text = (words: string): PinPart => line({ text: words })
const faint = (p: PinPart): PinPart => ({ ...p, faint: true })
const peek = (p: PinPart): PinPart => ({ ...p, peek: true })
const on = (p: PinPart, ...at: string[]): PinPart => ({ ...p, at })

const member = (kind: string, title: string, state: PinRun, sub: string): PinBody => ({
  head: { title },
  parts: [{ kind: 'critter', critter: { kind, name: kind } }, line(state), text(sub)],
})

const WORKING = { text: 'working · #1403', tone: 'work' }

export const PIN_CRITTER_S: PinView = {
  id: 1,
  route: '#/patrol/critters/steward',
  kind: 'member',
  widget: 'member',
  size: 's',
  cols: 2,
  rows: 1,
  sizes: LARGE,
  label: 'Sonny',
  body: member('steward', 'Sonny', WORKING, 'steward · issues'),
}

export const PIN_CRITTER_L: PinView = {
  ...PIN_CRITTER_S,
  id: 2,
  route: '#/patrol/critters/foreman',
  size: 'l',
  cols: 2,
  rows: 2,
  label: 'Forrest',
  body: member('foreman', 'Forrest', { text: 'waiting', tone: 'idle' }, 'foreman · tasks'),
}

export const PIN_FEATURE_S: PinView = {
  id: 3,
  route: '#/patrol/feature/bus',
  kind: 'feature',
  widget: 'feature',
  size: 's',
  cols: 2,
  rows: 1,
  sizes: LARGE,
  label: 'bus',
  body: {
    tone: 'done',
    head: { icon: 'Network', title: 'bus' },
    parts: [line({ text: 'live · ready', tone: 'done' })],
  },
  actions: [
    { cmd: 'refresh', args: { jobs: ['bus-prune', 'bus-sweep'] }, label: 'Refresh' },
    { cmd: 'plugins', label: 'Plugins' },
  ],
}

// Its state, then what is cut in its Peek and a dot per check and job.
export const PIN_FEATURE_L: PinView = {
  ...PIN_FEATURE_S,
  id: 4,
  route: '#/patrol/feature/docker',
  size: 'l',
  cols: 2,
  rows: 2,
  label: 'docker',
  body: {
    tone: 'idle',
    head: { icon: 'Container', title: 'docker' },
    parts: [
      line({ text: 'asleep · wakes on need', tone: 'idle' }),
      faint(text('The docker and kind power of the devkube')),
      { kind: 'dots', dots: ['done', 'done', 'work', 'fail', 'idle'].map(tone => ({ tone })) },
    ],
  },
}

export const PIN_PAGE: PinView = {
  id: 5,
  route: '#/patrol/deliveries',
  kind: 'page',
  widget: 'page',
  size: 'l',
  cols: 4,
  rows: 1,
  sizes: WIDE,
  label: 'Deliveries',
  body: { head: { icon: 'FileText', title: 'Deliveries' }, parts: [text('3 stuck · 12 open · 2 in work')] },
  actions: [
    { cmd: 'refresh', args: { jobs: ['deliveries'] }, label: 'Refresh' },
    { cmd: 'plugins', label: 'Plugins' },
  ],
}

export const PIN_RECORD: PinView = {
  id: 6,
  route: '#/patrol/feature/bus/record/delivery/5',
  kind: 'record',
  widget: 'record',
  size: 'l',
  cols: 4,
  rows: 1,
  sizes: WIDE,
  label: 'delivery',
  body: {
    head: { title: 'delivery' },
    parts: [{ kind: 'record', record: { table: 'delivery', id: '5', state: 'queued' } }, text('queued')],
  },
  actions: [
    { cmd: 'refresh', args: { jobs: ['deliveries'] }, label: 'Refresh' },
    { cmd: 'plugins', label: 'Plugins' },
  ],
}

export const PIN_LONG: PinView = {
  ...PIN_PAGE,
  id: 7,
  label: LONG,
  body: { head: { icon: 'FileText', title: LONG }, parts: [text(LONG)] },
}

// The `app` feature and the `user` member: 1x1, at most 1x2.
export const PIN_APP: PinView = {
  id: 11,
  route: '#/patrol/feature/app',
  kind: 'feature',
  widget: 'feature',
  size: 's',
  cols: 1,
  rows: 1,
  sizes: [s(1, 1), s(1, 2)],
  label: 'app',
  body: {
    tone: 'done',
    head: { icon: 'Boxes', title: 'app' },
    parts: [line({ text: 'live · ready', tone: 'done' }), faint(text('The loop and the page'))],
  },
}

export const PIN_USER: PinView = {
  id: 12,
  route: '#/patrol/critters/user',
  kind: 'member',
  widget: 'member',
  size: 's',
  cols: 1,
  rows: 1,
  sizes: [s(1, 1), s(1, 2)],
  label: 'You',
  body: member('user', 'You', { text: '2 waiting', tone: 'you' }, 'user · Your move'),
}

// Every member and feature size, a page and a record at 2x1.
export const PIN_CRITTER_1X1: PinView = { ...PIN_CRITTER_S, id: 21, cols: 1, rows: 1 }
export const PIN_FEATURE_1X1: PinView = { ...PIN_FEATURE_S, id: 22, cols: 1, rows: 1 }
export const PIN_PAGE_2X1: PinView = { ...PIN_PAGE, id: 23, cols: 2, rows: 1 }
export const PIN_RECORD_2X1: PinView = { ...PIN_RECORD, id: 24, cols: 2, rows: 1 }

const gauge = (label: string, title: string, percent: number, tone: string): PinGauge => ({
  label,
  title,
  percent,
  tone,
})
const meter = (g: PinGauge): PinPart => ({ kind: 'meter', gauges: [g] })

const LIVE = { text: 'live', tone: 'done' }
const NOT_LIVE = { text: 'not live', tone: 'fail' }
const READY = { text: 'ready', tone: 'done' }
const NOT_READY = { text: 'not ready', tone: 'fail' }
const DOT = { text: ' · ' }

const now = Math.floor(Date.now() / 1000)
const reset = Math.floor(new Date(2025, 0, 6, 14, 20).getTime() / 1000)

// The windows and words of a profile as the claude feature composes them: rings, words, the line at 4x1, bars, the Fable one in the Peek.
const usage = (words: PinRun[], gauges: PinGauge[], fable: PinGauge, rest: PinPart[] = []): PinPart[] => [
  on({ kind: 'rings', gauges: gauges.slice(0, 2) }, '2x1'),
  on(line(...words), '2x1', '4x2'),
  on(line(...words, ...gauges.map(g => ({ text: ` · ${g.label} ${g.percent}%` }))), '4x1'),
  ...gauges.map((g, i) => (i < 2 ? on(meter(g), '4x2') : on(meter(g), '2x1', '4x2'))),
  peek(meter(fable)),
  ...rest,
]

const account = (key: string, seen: number): PinPart[] => [
  faint(line({ text: '5h resets ', clock: reset }, DOT, { text: `account ${key}` })),
  peek(faint(line({ text: 'seen ', age: now - seen }))),
]

const FIVE = gauge('5h', 'five_hour', 38, 'done')
const SEVEN = gauge('7d', 'seven_day', 12, 'done')
const fable = (percent: number, tone = 'done') => gauge('Fable 7d', 'seven_day_overage_included', percent, tone)

const ACCOUNT: PinView = {
  id: 31,
  route: '#/patrol/feature/claude%2Fpatrol',
  kind: 'feature',
  widget: 'account',
  feature: 'claude/patrol',
  size: 'l',
  cols: 4,
  rows: 1,
  sizes: ACCOUNT_SIZES,
  label: 'claude/patrol',
  body: {
    tone: 'done',
    head: { icon: 'Gauge', title: 'patrol' },
    parts: usage([LIVE, DOT, READY], [FIVE, SEVEN], fable(4), account('3f2a9c1e', 150)),
  },
  actions: [{ cmd: 'plugins', label: 'Plugins' }],
}

const WORK: PinView = {
  ...ACCOUNT,
  route: '#/patrol/feature/claude%2Fwork',
  feature: 'claude/work',
  label: 'claude/work',
}

// The account widget of one profile, claude/NAME.
export const PIN_ACCOUNT_OK: PinView = ACCOUNT

export const PIN_ACCOUNT_NEAR: PinView = {
  ...WORK,
  id: 32,
  body: {
    tone: 'work',
    head: { icon: 'Gauge', title: 'work', word: NOT_READY },
    parts: usage(
      [LIVE, DOT, NOT_READY],
      [gauge('5h', 'five_hour', 91, 'work'), gauge('7d', 'seven_day', 64, 'done')],
      fable(20),
      account('dir:/Users/dev/.claude-second-profile', 330),
    ),
  },
}

export const PIN_ACCOUNT_REJECTED: PinView = {
  ...WORK,
  id: 33,
  body: {
    tone: 'fail',
    head: { icon: 'Gauge', title: 'work', word: NOT_LIVE },
    parts: usage(
      [NOT_LIVE, DOT, NOT_READY, DOT, { text: 'resets ', clock: reset, tone: 'fail' }],
      [gauge('5h', 'five_hour', 100, 'fail'), gauge('7d', 'seven_day', 87, 'work')],
      fable(30),
    ),
  },
}

const profile = (name: string, live: PinRun, ready: PinRun) => ({ name, live, ready })
const PROFILES = [
  profile('patrol', LIVE, READY),
  profile('work', NOT_LIVE, READY),
  profile('extra', LIVE, { text: 'not ready', tone: 'idle' }),
]
const VERSION = { text: '2.1.4', tone: 'done' }

// The account widget of claude: its summary of three profiles, and the claude check with its version.
export const PIN_ACCOUNT_THREE: PinView = {
  ...ACCOUNT,
  id: 38,
  route: '#/patrol/feature/claude',
  feature: 'claude',
  label: 'claude',
  cols: 4,
  rows: 2,
  body: {
    tone: 'fail',
    head: { icon: 'Gauge', title: 'claude' },
    parts: [
      {
        ...on({ kind: 'dots', spans: [VERSION] }, '2x1'),
        dots: PROFILES.map(p => ({
          tone: p.live.tone === 'fail' ? 'fail' : p.ready.tone,
          text: p.name.slice(0, 1),
          title: `${p.name} · ${p.live.text} · ${p.ready.text}`,
        })),
      },
      {
        ...on({ kind: 'dots' }, '4x1'),
        dots: PROFILES.flatMap(p => [
          { text: p.name },
          { tone: p.live.tone, title: `live: ${p.live.text}`, joined: true },
          { tone: p.ready.tone, title: `ready: ${p.ready.text}`, joined: true },
        ]),
      },
      ...PROFILES.map(p => line({ text: `${p.name} ` }, p.live, DOT, p.ready)),
      faint(line({ text: 'claude ' }, VERSION)),
    ],
  },
}

export const PIN_ACCOUNT_THREE_2X1: PinView = { ...PIN_ACCOUNT_THREE, id: 39, cols: 2, rows: 1 }

export const PIN_ACCOUNT_2X1: PinView = { ...ACCOUNT, id: 36, cols: 2, rows: 1 }

// Four windows: 5h and 7d in the rings; Fable 7d, never on a face, and Opus 7d, past the rings, in the Peek.
export const PIN_ACCOUNT_2X1_FOUR: PinView = {
  ...WORK,
  id: 37,
  cols: 2,
  rows: 1,
  body: {
    tone: 'work',
    head: { icon: 'Gauge', title: 'work', word: NOT_READY },
    parts: usage(
      [LIVE, DOT, NOT_READY],
      [
        gauge('5h', 'five_hour', 91, 'work'),
        gauge('7d', 'seven_day', 64, 'done'),
        gauge('Opus 7d', 'seven_day_opus', 8, 'done'),
      ],
      fable(100, 'fail'),
    ),
  },
}

// A profile with no 5h window: one ring, Fable in the Peek.
export const PIN_ACCOUNT_SEVEN: PinView = {
  ...ACCOUNT,
  id: 40,
  cols: 2,
  rows: 1,
  body: { ...ACCOUNT.body, parts: usage([LIVE, DOT, READY], [SEVEN], fable(4)) },
}

// A widget with more content than room: its icon in a 1x1 cell, the rest in its popover.
export const PIN_OVERFLOW: PinView = { ...PIN_FEATURE_L, id: 41, cols: 1, rows: 1 }

// A local feature's command, which the page knows by name only.
const RECHECK = 'sample-recheck'

const own = (id: number, widget: string, title: string, tone: string, part: PinPart): PinView => ({
  id,
  route: '#/patrol/feature/sample',
  kind: 'feature',
  widget,
  feature: 'sample',
  size: 's',
  cols: 1,
  rows: 1,
  sizes: OWN_SIZES,
  label: `sample · ${title}`,
  name: title,
  body: { tone, head: { icon: 'Puzzle', title }, parts: [part] },
})

// The own pins of a local feature: a count, a check, and a fail mark with its button.
export const PIN_OWN_COUNT = own(81, 'open-findings', 'Open findings', 'work', {
  kind: 'count',
  count: 3,
  tone: 'work',
  spans: [{ text: 'open findings' }],
})
export const PIN_OWN_DONE = own(82, 'last-check', 'Last check', 'done', {
  kind: 'mark',
  tone: 'done',
  spans: [{ text: 'all files in place' }],
})
export const PIN_OWN_FAIL: PinView = {
  ...own(83, 'broken-links', 'Broken links', 'fail', {
    kind: 'mark',
    tone: 'fail',
    spans: [{ text: '2 links lead nowhere' }],
  }),
  actions: [{ cmd: RECHECK, args: { scope: 'links' }, label: 'Recheck', confirm: 'Recheck every link' }],
}
export const PIN_OWN_OFF: PinView = {
  ...PIN_OWN_FAIL,
  id: 84,
  actions: PIN_OWN_FAIL.actions?.map(a => ({
    ...a,
    off: 'sample lacks git.push: allow it in config.yml under sample.allow',
  })),
}

const PIN_OWN_DEFAULT: PinView = {
  ...PIN_FEATURE_S,
  id: 80,
  route: '#/patrol/feature/sample',
  label: 'sample',
  name: 'sample',
  body: { tone: 'done', head: { title: 'sample' }, parts: [line({ text: 'ready', tone: 'done' })] },
  actions: undefined,
}

// The default pin of the local feature, then its own ones, at 1x1 and at 2x1.
export const PINS_OWN: PinView[] = ([1, 2] as const).flatMap(cols =>
  [PIN_OWN_DEFAULT, PIN_OWN_COUNT, PIN_OWN_DONE, PIN_OWN_FAIL].map(p => ({
    ...p,
    id: p.id + cols * 10,
    cols,
    rows: 1,
  })),
)

const filler = (n: number): PinView[] =>
  Array.from({ length: n }, (_, i) => ({ ...PIN_FEATURE_1X1, id: 100 + i, label: 'f' + i }))

// The overflow widget in the bottom row and last column of 2 rows of 6 columns.
export const PINS_EDGE_WIDE: PinView[] = [...filler(11), { ...PIN_OVERFLOW, id: 142 }]

// One pin of each kind and size.
export const PINS_EACH: PinView[] = [PIN_CRITTER_S, PIN_FEATURE_S, PIN_CRITTER_L, PIN_FEATURE_L, PIN_PAGE, PIN_RECORD]

// Every kind at every size it offers.
export const PINS_SIZES: PinView[] = [
  PIN_CRITTER_1X1,
  PIN_FEATURE_1X1,
  PIN_APP,
  PIN_USER,
  PIN_CRITTER_S,
  PIN_FEATURE_S,
  PIN_CRITTER_L,
  PIN_FEATURE_L,
  PIN_PAGE_2X1,
  PIN_RECORD_2X1,
  PIN_PAGE,
  PIN_RECORD,
  PIN_ACCOUNT_OK,
  { ...PIN_ACCOUNT_NEAR, id: 34, cols: 4, rows: 2 },
  { ...PIN_ACCOUNT_REJECTED, id: 35, cols: 2, rows: 1 },
  PIN_ACCOUNT_2X1,
  PIN_ACCOUNT_2X1_FOUR,
  PIN_ACCOUNT_SEVEN,
]

const titled = (p: PinView, label: string): PinView => ({
  ...p,
  label,
  body: { ...p.body, head: { ...p.body.head, title: label } },
})

// Past the 3 rows of a fold.
export const PINS_MANY: PinView[] = [
  ...PINS_EACH,
  { ...titled(PIN_FEATURE_S, 'events'), id: 8, route: '#/patrol/feature/events' },
  {
    ...PIN_CRITTER_S,
    id: 9,
    label: 'Ines',
    route: '#/patrol/critters/inspector',
    body: member('inspector', 'Ines', WORKING, 'inspector · reviews'),
  },
]

export const PINS_LONG: PinView[] = [PIN_LONG, { ...titled(PIN_CRITTER_S, LONG), id: 10 }]

export const PINS_NONE: PinView[] = []

// What a feature page and a member page list in their Pins section, at the page's own sizes.
export const CATALOG_FEATURE: PinView[] = [
  { ...PIN_FEATURE_L, id: 51, cols: 2, rows: 1, pinned: true, name: 'docker' },
  {
    ...titled(PIN_PAGE, 'Checks'),
    id: 52,
    name: 'checks',
    route: '#/patrol/feature/docker/checks',
  },
]

export const CATALOG_OWN: PinView[] = [PIN_OWN_DEFAULT, PIN_OWN_COUNT, PIN_OWN_DONE, PIN_OWN_OFF].map((p, i) => ({
  ...p,
  id: -(i + 1),
  cols: 1,
  rows: 1,
}))

export const CATALOG_MEMBER: PinView[] = [
  { ...PIN_CRITTER_S, id: 61, cols: 2, rows: 1, pinned: true, name: 'steward' },
  { ...PIN_ACCOUNT_OK, id: 62, cols: 4, rows: 1, name: 'account' },
]
