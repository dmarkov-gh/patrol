import clsx from 'clsx'
import { Package, Rocket, Server, ShieldCheck, UserMinus, UserPlus } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'

import { AsksBadge, ciAct, codeAct, critter, designAct, MRGlyph, reviewerAct, row, sageAct } from '../scene/acts'
import { type Mood } from '../scene/critter'
import { Hero, headIcon } from '../scene/hero'
import { useQueryScene, type JobLike } from '../scene/jobs'
import { STATE_WORD, type StateTone } from '../lib/state'
import { YouPartner, type SceneAct, type RailTone } from '../scene/scene'
import { CrewList } from '../crew/crew-section'
import { crewEntries, type Entry } from '../crew/families'
import { pausedStations, stations } from '../lib/stations'
import { BoardFixture } from '../lib/store'
import { testBoard } from './test-board'
import { type Fixture } from '../features/page'

import type { AgentRow, SessionRow, ShellRow, TaskRow, Tone } from '../lib/types'

const demoJob = (name: string, label: string, service?: string): JobLike => ({ name, label, service, state: 'ok' })

const DEMO_JOBS: JobLike[] = [
  demoJob('jira', 'Jira'),
  demoJob('reviews', 'Reviews', 'GitLab'),
  demoJob('mrs', 'MRs', 'GitLab'),
  demoJob('plugins', 'Plugins'),
  demoJob('rollouts', 'Rollouts', 'Kubernetes'),
  demoJob('releases', 'Releases', 'GitLab'),
  demoJob('deployed', 'Deployed', 'Kubernetes'),
  demoJob('items', 'Items'),
  demoJob('sessions', 'Sessions'),
]

export function QueryDemo() {
  const [state, setState] = useState<Record<string, string>>({})
  useEffect(() => {
    const timers = new Set<number>()
    let live = true
    const go = (name: string) => {
      if (!live) return
      setState(s => ({ ...s, [name]: 'running' }))
      timers.add(
        window.setTimeout(
          () => {
            setState(s => ({ ...s, [name]: Math.random() < 0.25 ? 'error' : 'ok' }))
            timers.add(window.setTimeout(() => go(name), 600 + Math.random() * 3000))
          },
          400 + Math.random() * 3600,
        ),
      )
    }
    DEMO_JOBS.forEach(j => timers.add(window.setTimeout(() => go(j.name), Math.random() * 3000)))
    return () => {
      live = false
      timers.forEach(clearTimeout)
    }
  }, [])
  const query = useQueryScene(DEMO_JOBS.map(j => ({ ...j, state: state[j.name] ?? 'ok' })))
  return (
    <PatrolDemo
      act={
        query.line
          ? { kind: 'query', jobs: query.jobs, line: query.line }
          : { kind: 'idle', stations, line: 'next refresh 12:40' }
      }
    />
  )
}

export function PatrolDemo({
  act,
  mood = 'busy',
  state = 'running',
  tone = 'work',
}: {
  act: SceneAct
  mood?: Mood
  state?: string
  tone?: Tone
}) {
  return (
    <Hero
      act={act}
      mascot={size => critter('patrol', 'patrol', mood, size)}
      title="Patrol"
      tone={tone}
      state={state}
      actions={[]}
    />
  )
}

export const PATROL_ACTS: [string, SceneAct, Mood?, string?][] = [
  [
    'planner',
    {
      kind: 'planner',
      id: 'planner',
      partner: critter('planner', 'DEMO-101'),
      text: 'home',
      line: 'talks to DEMO-101: home',
    },
  ],
  ['steward-start', { kind: 'steward-start', partner: critter('steward', 'steward'), line: 'starts the steward' }],
  [
    'steward',
    {
      kind: 'steward',
      partner: critter('steward', 'steward', 'winding'),
      text: 'wrap up',
      flag: 'wrap up',
      line: 'messages the steward: wrap up',
    },
  ],
  ['idle', { kind: 'idle', stations, line: 'next refresh 12:40' }, 'idle'],
  [
    'paused',
    { kind: 'idle', stations: pausedStations(), line: 'Jira, GitLab, Kubernetes · sessions run' },
    'idle',
    'paused · manual',
  ],
]

const ago = (min: number) => Math.floor(Date.now() / 1000) - min * 60

const demoSage = (desc: string) => sageAct({ id: 'sage', type: 'sage', desc, model: 'fable', epoch: ago(3) })

const DEMO_CODERS: AgentRow[] = ['opus', 'sonnet', 'haiku', 'sonnet'].map((model, n) => ({
  id: 'c' + n,
  type: 'general-purpose',
  desc: '',
  model,
}))

const DEMO_DESIGNER: AgentRow = { id: 'd0', type: 'designer', desc: 'Check #/issues', model: 'opus', epoch: ago(1) }

export const STEWARD_ACTS: [string, SceneAct][] = [
  ['wrap', { kind: 'wrap', partner: critter('patrol', 'patrol'), text: 'patrol: wrap up', line: 'patrol: wrap up' }],
  [
    'sage',
    { ...demoSage('Should the gate split env -S arguments?'), line: 'asking the sage', title: 'asking the sage' },
  ],
  ['review', { ...reviewerAct('reviewing'), title: 'reviewing' }],
  ['design', { ...designAct(DEMO_DESIGNER, 'design review #89'), title: 'design review #89' }],
  ['code', { ...codeAct(DEMO_CODERS, 'coding · reviewing'), title: 'coding · reviewing' }],
  ['duty', { kind: 'duty', icon: ShieldCheck, line: 'runs security checks' }],
  ['idle', { kind: 'idle', line: 'dozing · nothing in hand' }],
]

const DEMO_AGENTS: AgentRow[] = [
  {
    id: 'a1',
    type: 'general-purpose',
    desc: '#837 Trace how the gate splits env -S arguments across the hook',
    model: 'opus',
    effort: 'high',
    epoch: ago(2),
  },
  { id: 'a2', type: 'general-purpose', desc: 'Update the card facts', model: 'sonnet', epoch: ago(14) },
  { id: 'a3', type: 'Explore', desc: 'Find every caller of the gate', model: 'haiku', epoch: ago(1) },
  {
    id: 'a4',
    type: 'mr-reviewer',
    desc: 'Review !92 against the plan',
    model: 'sonnet',
    effort: 'medium',
    epoch: ago(6),
  },
  {
    id: 'a5',
    type: 'sage',
    desc: 'Should the gate split env -S arguments?',
    model: 'fable',
    epoch: ago(3),
  },
]
const DEMO_SHELLS: ShellRow[] = [
  { id: 's1', desc: 'npm run build --watch', epoch: ago(21) },
  { id: 's2', desc: 'go test ./... -run Gate', epoch: ago(4) },
]
const DEMO_WORKER: SessionRow = {
  name: 'item:41:coder:2',
  kind: 'step',
  task: 'DEMO-1',
  repo: 'pictures',
  state: 'running',
  busy: true,
  epoch: ago(9),
  ctx: 85,
  model: 'sonnet',
}
const DEMO_WORKER_IDLE: SessionRow = {
  name: 'item:42:reviewer:1',
  kind: 'step',
  task: 'DEMO-1',
  repo: 'api',
  state: 'running',
  epoch: ago(60),
  model: 'sonnet',
}

const DEMO_OWNER: SessionRow = {
  name: 'item:94:coder:1',
  kind: 'step',
  state: 'running',
  busy: true,
  epoch: ago(120),
  ctx: 42,
  model: 'opus',
  effort: 'high',
  agents: DEMO_AGENTS,
  shells: DEMO_SHELLS,
}

const LONG_AGENT: AgentRow = {
  id: 'a9',
  type: 'general-purpose',
  desc: '#837 Trace how the gate splits env -S arguments across the whole hook chain and report every split it cannot read back',
  model: 'claude-opus-with-a-long-model-name',
  effort: 'xhigh',
  epoch: ago(40),
}
const LONG_SHELL: ShellRow = {
  id: 's9',
  desc: 'go test ./internal/gate/... -run TestSplitEnvArgumentsAcrossTheWholeHookChain -count=1 -v',
  epoch: ago(7),
}
const ASKING: SessionRow = {
  name: 'DEMO-7',
  kind: 'planner',
  task: 'DEMO-7',
  state: 'running',
  epoch: ago(5),
  ctx: 64,
  model: 'opus',
}
const ASKING_TASK: TaskRow = {
  key: 'DEMO-7',
  summary: 'Split the gate',
  status: 'In Progress',
  line: 'question',
  tone: 'you',
  planner: true,
  asks: true,
  workers: 0,
  repos: [],
  worktrees: [],
  news: [],
  can: {},
}
const ASKING_BOARD = testBoard({
  groups: [{ name: 'In progress', open: true, tasks: [ASKING_TASK] }],
  sessions: [ASKING, DEMO_WORKER],
  moves: [{ id: 1, at: 1, kind: 'question', sender: 'DEMO-7', task: 'DEMO-7', text: 'Split the gate?', options: [] }],
})

// The crew of a fixture: long texts, an ended worker at its context limit and one with no model, a planner asking, nobody.
function tilesOf(fixture: Fixture | undefined, agents: AgentRow[]): Entry[] {
  const steward = (s: SessionRow) => crewEntries([s], { kind: 'steward' })
  const patrol = (...s: SessionRow[]) => crewEntries(s, { kind: 'patrol' })
  switch (fixture) {
    case 'empty':
      return []
    case 'long':
      return [
        ...steward({
          ...DEMO_OWNER,
          item: 'issue',
          agents: [...agents, LONG_AGENT],
          shells: [...DEMO_SHELLS, LONG_SHELL],
        }),
        ...patrol(
          {
            ...DEMO_WORKER,
            name: 'item:4120:coder:12',
            model: 'claude-sonnet-with-a-long-model-name',
            effort: 'xhigh',
          },
          DEMO_WORKER_IDLE,
        ),
      ]
    case 'failing':
      return [
        ...steward({ ...DEMO_OWNER, item: 'issue', state: 'ended', busy: false, ctx: 96, agents: [], shells: [] }),
        ...patrol({ ...DEMO_WORKER, ctx: 96, model: undefined }, { ...DEMO_WORKER_IDLE, wind: 'saving its card' }),
      ]
    case 'waiting':
      return patrol(ASKING, DEMO_WORKER)
  }
  return [...steward({ ...DEMO_OWNER, agents }), ...patrol(DEMO_WORKER, DEMO_WORKER_IDLE)]
}

export function TilesDemo({ fixture }: { fixture?: Fixture }) {
  const [n, setN] = useState(DEMO_AGENTS.length)
  const entries = tilesOf(fixture, DEMO_AGENTS.slice(0, n))
  return (
    <BoardFixture.Provider value={fixture === 'waiting' ? ASKING_BOARD : null}>
      <div className="flex flex-col gap-2">
        <button
          type="button"
          onClick={() => setN(v => (v ? v - 1 : DEMO_AGENTS.length))}
          title={n ? 'Drop an agent' : 'Bring them back'}
          aria-label={n ? 'Drop an agent' : 'Bring them back'}
          className={clsx(headIcon, 'self-start border-line bg-panel hover:bg-hover')}
        >
          {n ? <UserMinus className="size-3.5" /> : <UserPlus className="size-3.5" />}
        </button>
        <div inert className="card w-[430px] max-w-full p-3">
          {(['pets', 'list', 'mini'] as const).map(mode => (
            <div key={mode} className="mb-3 last:mb-0">
              <div className="mb-1 font-mono text-[11px] text-faint">{mode}</div>
              <CrewList entries={entries} mode={mode} />
            </div>
          ))}
        </div>
      </div>
    </BoardFixture.Provider>
  )
}

export function demoState(view: string, name: string, act: SceneAct): { tone: StateTone; state: string } {
  const tones = act.rail?.stations.map(st => st.tone) ?? []
  const line = typeof act.line === 'string' ? act.line : ''
  if (tones.includes('fail')) return { tone: 'fail', state: STATE_WORD.fail }
  if (act.kind === 'you' || tones.includes('you') || /waits? for you|^next:/.test(line)) {
    const verbs: Record<string, string> = { reviews: 'Review', 'ready for prod': 'Deploy to prod' }
    return { tone: 'you', state: act.flag ?? verbs[view === 'reviews' ? view : name] ?? 'Answer planner' }
  }
  const tone: StateTone = 'work'
  if (act.kind === 'idle') return { tone: 'idle', state: STATE_WORD.idle }
  return { tone, state: STATE_WORD[tone] }
}

type ViewDemo = {
  view: string
  mascot: ReactNode
  title: string
  acts: [string, SceneAct][]
}

const demoRow = (
  ids: string[],
  mk: (id: string, n: number) => { node: ReactNode; busy?: boolean },
  line: string,
  max: number,
): SceneAct =>
  row(
    ids.map((id, n) => ({ id, ...mk(id, n) })),
    line,
    max,
  )
const demoRail = (
  stage: RailTone,
  prod: RailTone,
  at: number,
  travel: boolean,
  line: string,
  subs: [string, string] = ['v1.4.2', 'v1.4.1'],
): SceneAct => ({
  kind: 'rail',
  id: 'deploy',
  line,
  rail: {
    at,
    travel,
    token: Package,
    stations: [
      { key: 'stage', label: 'Stage', sub: subs[0], icon: Server, tone: stage },
      { key: 'prod', label: 'Prod', sub: subs[1], icon: Rocket, tone: prod },
    ],
  },
})
const hqMood = (n: number): Mood => (['busy', 'asks', 'idle', 'busy', 'winding'] as const)[n % 5]

export const VIEW_DEMOS: ViewDemo[] = [
  {
    view: 'task',
    mascot: critter('planner', 'DEMO-101', 'busy', 64),
    title: 'Gate env -S arguments',
    acts: [
      [
        'worker',
        {
          kind: 'planner',
          id: 'w',
          partner: critter('worker', 'DEMO-101:pictures'),
          flag: 'pictures',
          line: 'talks to worker pictures',
        },
      ],
      [
        'sage',
        { ...demoSage('Should the gate split env -S arguments?'), line: 'asking the sage', title: 'asking the sage' },
      ],
      ['reviewer', reviewerAct('reviewer: Review !92 against the plan', 'rv')],
      ['designer', designAct(DEMO_DESIGNER, 'designer: Check #/issues')],
      ['coders', codeAct(DEMO_CODERS, '4 helpers at work')],
      ['ci running', ciAct({ name: 'pictures !92', badge: 'CI running' })],
      ['ci failed', ciAct({ name: 'pictures !92', badge: 'CI failed' })],
      [
        'asks you',
        {
          kind: 'you',
          id: 'you',
          partner: <YouPartner />,
          line: 'waits for you · plan ready for approval',
        },
      ],
      ['idle', { kind: 'idle', line: 'no part in work' }],
    ],
  },
  {
    view: 'review',
    mascot: critter('review', 'review:7', 'busy', 64),
    title: '!92 Split env -S in the gate',
    acts: [
      [
        'reads the MR',
        { kind: 'review', id: 'read', partner: <MRGlyph />, text: 'Split env -S in the gate', line: 'reads the MR' },
      ],
      ['sage', demoSage('Is the split safe for quoted args?')],
      [
        'waits for the author',
        {
          kind: 'wait',
          id: 'wait',
          partner: critter('author', 'anna', 'idle'),
          text: 'waiting for fixes',
          line: 'waits for anna to fix',
        },
      ],
      ['idle', { kind: 'idle', line: 'no review in hand' }],
    ],
  },
  {
    view: 'tasks',
    mascot: <YouPartner />,
    title: 'Tasks',
    acts: [
      [
        'waiting',
        demoRow(
          ['DEMO-108', 'DEMO-109', 'review:7', 'DEMO-112'],
          id => ({
            node: <AsksBadge>{critter(id.startsWith('review') ? 'review' : 'planner', id, 'asks', 48)}</AsksBadge>,
          }),
          'next: DEMO-108, DEMO-109, review 7, …',
          5,
        ),
      ],
      [
        'running',
        demoRow(
          ['DEMO-101', 'DEMO-102', 'DEMO-103', 'DEMO-104', 'DEMO-105', 'DEMO-106', 'DEMO-107'],
          (id, n) => ({ node: critter('planner', id, hqMood(n), 52) }),
          'DEMO-101 is running',
          5,
        ),
      ],
      ['stage deploy', demoRail('work', 'idle', 0, false, 'pictures v1.4.2: deploying to stage')],
      ['to prod', demoRail('done', 'work', 0, true, 'pictures v1.4.2: deploying to prod')],
      ['ready for prod', demoRail('done', 'you', 0.5, false, 'pictures v1.4.2: ready for prod')],
      ['deploy check', demoRail('done', 'work', 1, false, 'checks pictures on prod')],
      ['failed', demoRail('fail', 'idle', 0, false, 'pictures v1.4.2: stage failed')],
      ['idle', { kind: 'idle', line: 'no planner running' }],
    ],
  },
  {
    view: 'reviews',
    mascot: critter('review', 'reviews', 'busy', 64),
    title: 'Reviews',
    acts: [
      [
        'in progress',
        {
          kind: 'review',
          id: 'reviews',
          partner: <MRGlyph />,
          text: 'Split env -S in the gate',
          line: 'Split env -S in the gate waits for you',
        },
      ],
      ['idle', { kind: 'idle', line: 'Split env -S in the gate waits for you' }],
    ],
  },
]
