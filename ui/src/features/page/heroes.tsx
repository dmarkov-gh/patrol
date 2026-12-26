import clsx from 'clsx'
import {
  CheckCheck,
  CircleHelp,
  CirclePause,
  Coffee,
  Eye,
  MessagesSquare,
  Moon,
  PlugZap,
  Plus,
  RotateCcw,
  TriangleAlert,
  Unplug,
  type LucideIcon,
} from 'lucide-react'
import { Fragment, useState, type ComponentProps, type ReactNode } from 'react'

import {
  BoardFixture,
  BODIES,
  CAST,
  Cmd,
  Critter,
  Crowd,
  FullSpot,
  GridSpots,
  HEADS,
  Hero,
  LiveCritter,
  macSpot,
  MiniStrip,
  Peek,
  SET_MEMBERS,
  Spot,
  SPOT_KINDS,
  spotOf,
  Spots,
  spotSet,
  useBefore,
  usePanel,
  type Face,
  type GridSpot,
  type Pose,
  type SpotKindKey,
  type SpotSet,
} from '../../sdk'
import {
  Caption,
  demoState,
  deputySpot,
  HERO_BUSY,
  HERO_IDLE,
  HeroEvents,
  InboxSpot,
  Item,
  KitSection,
  leaderNextSpot,
  leaderRunSpot,
  OutsideSpot,
  PATROL_ACTS,
  PatrolDemo,
  PatrolHero,
  QueryDemo,
  STEWARD_ACTS,
  StewardHero,
  tasksStage,
  testBoard,
  TilesDemo,
  usePatrolStage,
  useTaskStage,
  VIEW_DEMOS,
} from '../../sdk/kit'
import { HERO_ITEMS, type Fixture } from './catalog'

import type { Act, IssueRow, MRRow, SceneAct, SessionRow, SlotItem, TaskRow, Tone, UserAct } from '../../sdk'

// In the sidebar column a hero is the panel's band: edge to edge between the lines above and below it.
function Act({ name, children }: { name: string; children: ReactNode }) {
  const panel = usePanel()
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <Caption>{name}</Caption>
      <div className={clsx(panel && '-mx-3 border-t border-line')}>{children}</div>
    </div>
  )
}

// The ring a played event draws on the spot it concerns; Replay draws it again.
function ReactionsDemo() {
  const [run, setRun] = useState(1)
  return (
    <div className="flex flex-col items-start gap-2">
      <div className="grid w-full max-w-md grid-cols-2 gap-1.5">
        <Spot icon={MessagesSquare} label="Talk" text="Planner · denied" flash={{ key: run, tone: 'fail' }}>
          <span className="t-fail tone truncate text-meta">✕ history is written by patrol</span>
        </Spot>
        <Spot icon={MessagesSquare} label="Talk" text="Planner · says" flash={{ key: run, tone: 'accent' }}>
          <span className="truncate text-meta">go on with the plan</span>
        </Spot>
      </div>
      <Cmd
        cmd=""
        icon={<RotateCcw className="size-3.5" />}
        title="Replay the flash"
        ariaLabel="Replay the flash"
        onPress={() => setRun(n => n + 1)}
      />
    </div>
  )
}

const MOODS: { mood: Pose; label: string }[] = [
  { mood: 'busy', label: 'working' },
  { mood: 'asks', label: 'asks you' },
  { mood: 'waits', label: 'waits' },
  { mood: 'idle', label: 'asleep' },
  { mood: 'winding', label: 'packing up' },
  { mood: 'rest', label: 'portrait' },
]

// Kinds outside the registry that still draw.
const CAST_EXTRA: string[] = ['patrol', 'shell', 'user', 'kitten', 'scout']

export const castKinds = () => [...Object.keys(CAST), ...CAST_EXTRA.filter(k => !Object.hasOwn(CAST, k))]

// A tile per kind and the picked kind's body by head table; Compare's Current column has no table.
export function CastBlock() {
  const before = useBefore()
  const [picked, setPicked] = useState('patrol')
  const kinds = castKinds()
  const cell = 'w-14 min-w-14 p-0.5 text-center align-middle'
  return (
    <div data-cast-block className="flex min-w-0 flex-col gap-3">
      <div className="grid grid-cols-[repeat(auto-fill,minmax(4.5rem,1fr))] gap-1">
        {kinds.map(kind => (
          <button
            key={kind}
            type="button"
            data-tile={kind}
            aria-pressed={kind === picked}
            onClick={() => setPicked(kind)}
            className={clsx(
              'flex min-w-0 flex-col items-center gap-0.5 rounded-md border p-1',
              kind === picked ? 'border-accent' : 'border-transparent',
            )}
          >
            <Critter kind={kind} name="sample" mood="rest" size={40} />
            <span className="w-full truncate font-mono text-time text-mute">{kind}</span>
          </button>
        ))}
      </div>
      <label className="flex items-center gap-2 text-meta text-mute">
        Kind
        <select
          aria-label="Kind"
          value={picked}
          onChange={e => setPicked(e.target.value)}
          className="rounded-md border border-line bg-transparent px-1 py-0.5 font-mono text-time"
        >
          {kinds.map(k => (
            <option key={k} value={k}>
              {k}
            </option>
          ))}
        </select>
      </label>
      {!before && (
        <div className="overflow-x-auto">
          <table data-pairs className="table-fixed border-collapse text-time">
            <thead>
              <tr>
                <td className={cell} />
                {HEADS.map(head => (
                  <th key={head} scope="col" className={clsx(cell, 'font-mono font-normal text-mute')}>
                    {head}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {BODIES.map(body => (
                <tr key={body}>
                  <th scope="row" className={clsx(cell, 'font-mono font-normal text-mute')}>
                    {body}
                  </th>
                  {HEADS.map(head => (
                    <td key={head} data-pair={body + '/' + head} className={cell}>
                      <span className="flex justify-center">
                        <Critter kind={picked} name="sample" mood="busy" size={44} pose={{ body, head }} />
                      </span>
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <div className="flex flex-col gap-1">
        <span className="text-meta font-medium text-mute">Moods</span>
        <div className="flex flex-wrap items-end gap-3">
          {MOODS.map(x => (
            <span key={x.mood} data-mood={x.mood} className="flex w-14 flex-col items-center gap-0.5">
              <Critter kind={picked} name="sample" mood={x.mood} size={44} />
              <span className="text-time text-mute">{x.mood}</span>
            </span>
          ))}
        </div>
      </div>
      <div className="flex flex-col gap-1">
        <span className="text-meta font-medium text-mute">Heads</span>
        <div className="flex flex-wrap items-end gap-3">
          {castKinds().map(k => (
            <span key={k} data-head-kind={k} className="flex w-14 flex-col items-center gap-0.5">
              <span className="flex border border-line">
                <Critter kind={k} name="sample" mood="idle" size={28} head />
              </span>
              <span className="text-time text-mute">{k}</span>
            </span>
          ))}
        </div>
      </div>
    </div>
  )
}

const face = (kind: string, name: string): Face => ({ key: name, kind, name, tip: name })

const SPOTS_DEMO = (n: number): SceneAct => ({
  kind: 'node',
  id: 'stage',
  node: (
    <Spots
      spots={Array.from({ length: n }, (_, i) => (
        <Spot key={i} icon={MessagesSquare} label="Talk" text={`spot ${i + 1}`}>
          <span className="truncate text-meta">says something</span>
        </Spot>
      ))}
      say={{ text: 'All clear', tone: 'idle' }}
    />
  ),
  line: n + (n === 1 ? ' spot' : ' spots'),
})

const GRID_WORDS = [
  'Checks',
  'Update',
  'Stop',
  'Cmds',
  'Talk',
  'Sess',
  'Auto',
  'Jobs',
  'Mail',
  'Disk',
  'Docker',
  'Queue',
  'Hooks',
  'Logs',
]

// Demo spots on the Patrol grid: each `size` at max and min alike, the first heaviest.
const gridSpot = (word: string, i: number, n: number, size: [number, number]): GridSpot => ({
  key: word,
  fit: { min: size, max: size, weight: n - i },
  icon: MessagesSquare,
  label: word,
  node: (
    <Spot key={word} icon={MessagesSquare} label={word} text={`spot ${i + 1}`}>
      <span className="truncate text-meta">says something</span>
    </Spot>
  ),
})

const GRID_DEMO = (n: number, size: [number, number]): SceneAct => ({
  kind: 'node',
  id: 'stage',
  node: <GridSpots spots={GRID_WORDS.slice(0, n).map((word, i) => gridSpot(word, i, n, size))} />,
  line: n + (n === 1 ? ' spot' : ' spots'),
})

type HeroOver = Partial<ComponentProps<typeof Hero>>

const kitten = (mood: Pose) => (size: number) => <Critter kind="kitten" name="demo" mood={mood} size={size} />
const robot = (mood: Pose) => (size: number) => <Critter kind="patrol" name="patrol" mood={mood} size={size} />
const say = (text: string, tone: Tone, sub?: string, icon?: LucideIcon): SceneAct => ({
  kind: 'node',
  id: text,
  node: <Spots spots={[]} say={{ text, tone, sub, icon }} />,
  line: sub ?? text,
})

function DemoHero(over: HeroOver) {
  return (
    <Hero act={SPOTS_DEMO(2)} mascot={kitten('busy')} title="Nick" state="working" tone="work" actions={[]} {...over} />
  )
}

const one = (name: string, over: HeroOver) => (
  <Act name={name}>
    <DemoHero {...over} />
  </Act>
)

const PAUSED = <CirclePause key="p" className="size-4 text-mute" aria-label="Intake paused" />
const ASKS = <CircleHelp key="a" className="t-you tone size-4" aria-label="Asks you" />

// patrol's robot in each state it draws, with the hero tone that poses it live and the state's name.
const BOT_POSES: [Pose, Tone, string][] = [
  ['busy', 'work', 'work'],
  ['waits', 'done', 'done · charging'],
  ['waits', 'idle', 'idle · asleep'],
  ['stale', 'you', 'stale'],
  ['asks', 'you', 'asks you'],
  ['winding', 'work', 'stopping'],
  ['idle', 'idle', 'away · off'],
  ['waits', 'fail', 'fail · broken'],
]
const LIVE_HEROES = [
  'planner',
  'chat',
  'review',
  'rollout',
  'scout',
  'kitten',
  'user',
  'editor',
  'architect',
  'designer',
  'tortoise',
  'monkey',
  'badger',
  'squirrel',
  'magpie',
  'lemur',
  'supervisor',
  'chameleon',
  'pipeline',
  'shell',
]
const LIVE_TONES: Tone[] = ['work', 'done', 'idle', 'you', 'fail']
const BOT_HEADS = BOT_POSES.filter(([m, t], i) => t === 'fail' || BOT_POSES.findIndex(p => p[0] === m) === i)

const STATES: Record<string, () => ReactNode> = {
  Off: () => (
    <>
      {one('lights out · not ready', { off: 'not-ready', state: 'off', tone: 'idle', act: say('', 'idle') })}
      {one('lamp lit · not live', { off: 'not-live', lit: true, state: 'off', tone: 'idle', act: say('', 'idle') })}
    </>
  ),
  Away: () => (
    <>
      {one('mechanic · garage', { who: 'mechanic', away: true, state: 'idle', tone: 'idle', act: say('', 'idle') })}
      {one('inspector · board', { who: 'inspector', away: true, state: 'idle', tone: 'idle', act: say('', 'idle') })}
      {one('any other role · mug', { who: 'steward', away: true, state: 'idle', tone: 'idle', act: say('', 'idle') })}
    </>
  ),
  Idle: () =>
    one('nothing in hand', {
      mascot: kitten('idle'),
      state: 'idle',
      tone: 'idle',
      act: say('All clear', 'done', 'nothing in hand, no new issues', CheckCheck),
    }),
  Working: () =>
    one('slots in use', {
      state: 'working',
      tone: 'work',
      note: '2 of 4 slots',
      act: say('On it', 'work', '2 of 4 slots'),
    }),
  Waiting: () =>
    one('turn ended', {
      mascot: kitten('waits'),
      state: 'waiting',
      tone: 'idle',
      act: say('Waiting', 'idle', 'for the planner of DEMO-101'),
    }),
  'Asks you': () =>
    one('an open question', {
      mascot: kitten('asks'),
      state: 'asks you',
      tone: 'you',
      icons: [ASKS],
      act: say('Waits only for you', 'you', 'nothing else in work · 2 questions'),
    }),
  Finishing: () =>
    one('intake paused', {
      state: 'finishing',
      tone: 'work',
      icons: [PAUSED],
      act: say('On a break', 'idle', 'intake paused · finishing what is in hand', Coffee),
    }),
  Stopping: () =>
    one('patrol stops', {
      mascot: kitten('winding'),
      state: 'stopping',
      tone: 'work',
      act: say('Stopping', 'work', 'sessions are saving', Unplug),
    }),
  'Not responding': () =>
    one('state unavailable', {
      mascot: kitten('waits'),
      state: 'not responding',
      tone: 'fail',
      act: say('Not responding', 'fail', 'no answer for 3 min', TriangleAlert),
    }),
  'Live heroes': () => (
    <>
      {LIVE_HEROES.map(who => (
        <Act key={who} name={`${who} · poses by tone`}>
          <div data-hero className="grid grid-cols-5 gap-y-3 py-3">
            {LIVE_TONES.map(t => (
              <span key={t} className="flex flex-col items-center gap-1 text-meta text-mute">
                <LiveCritter tone={t}>
                  <Critter kind={who} name={who} mood="busy" size={56} />
                </LiveCritter>
                {t}
              </span>
            ))}
          </div>
        </Act>
      ))}
    </>
  ),
  Patrol: () => (
    <>
      <Act name="poses by state">
        <div data-hero className="grid grid-cols-4 gap-y-3 py-3">
          {BOT_POSES.map(([m, t, label]) => (
            <span key={label} className="flex flex-col items-center gap-1 text-meta text-mute">
              <LiveCritter tone={t}>
                <Critter kind="patrol" name="patrol" mood={m} size={56} />
              </LiveCritter>
              {label}
            </span>
          ))}
        </div>
      </Act>
      <Act name="heads by state · crew, rows and banter; hover reacts">
        <div className="grid grid-cols-7 gap-y-2 py-3">
          {BOT_HEADS.map(([m, t, label]) => (
            <span
              key={label}
              className="flex flex-col items-center gap-1 text-center text-time leading-tight text-mute"
            >
              <Critter kind="patrol" name="patrol" mood={m} size={32} head tone={t === 'fail' ? 'fail' : undefined} />
              {label}
            </span>
          ))}
        </div>
      </Act>
      <Act name="the page's hero · nobody works">
        <BoardFixture.Provider value={HERO_IDLE}>
          <PatrolHero b={HERO_IDLE} />
        </BoardFixture.Provider>
      </Act>
      <Act name="the page's hero · two sessions at work">
        <BoardFixture.Provider value={HERO_BUSY}>
          <PatrolHero b={HERO_BUSY} />
        </BoardFixture.Provider>
      </Act>
      {one('watching', {
        title: 'Patrol',
        mascot: robot('waits'),
        state: 'idle',
        tone: 'done',
        act: say('Watching', 'done', 'all jobs refreshed', Eye),
      })}
      {one('away', {
        title: 'Patrol',
        mascot: robot('idle'),
        state: 'away',
        tone: 'idle',
        act: say('Away', 'idle', 'the Mac is locked or asleep · checks and messages wait', Moon),
      })}
      {one('disconnected', {
        title: 'Patrol',
        mascot: robot('waits'),
        state: 'not responding',
        tone: 'fail',
        act: say('Disconnected', 'fail', 'patrol is not answering this page', PlugZap),
      })}
    </>
  ),
}

const LIGHTS: [string, HeroOver][] = [
  ['work · shimmers', { state: 'working', tone: 'work', act: say('On it', 'work', 'the light shimmers') }],
  [
    'you · pulses',
    {
      mascot: kitten('asks'),
      state: 'asks you',
      tone: 'you',
      act: say('Waits only for you', 'you', 'the light pulses'),
    },
  ],
  [
    'fail · interference',
    {
      mascot: kitten('waits'),
      state: 'not responding',
      tone: 'fail',
      act: say('Not responding', 'fail', 'the light interferes', TriangleAlert),
    },
  ],
  [
    'done · still',
    {
      mascot: kitten('idle'),
      state: 'done',
      tone: 'done',
      act: say('All clear', 'done', 'the light stands', CheckCheck),
    },
  ],
  [
    'idle · still, faintest',
    { mascot: kitten('idle'), state: 'idle', tone: 'idle', act: say('Waiting', 'idle', 'the light stands') },
  ],
]

const LIGHT_STATES: Record<string, () => ReactNode> = {
  Light: () => (
    <div className="grid grid-cols-[repeat(auto-fill,minmax(22rem,1fr))] gap-x-3 gap-y-2">
      {LIGHTS.map(([name, over]) => (
        <Fragment key={name}>{one(name, over)}</Fragment>
      ))}
    </div>
  ),
}

const LAYOUTS: Record<string, () => ReactNode> = {
  'Fixed scene': () => (
    <>
      {[1, 2, 3, 4].map(n => (
        <Fragment key={n}>{one(n + (n === 1 ? ' spot' : ' spots'), { act: SPOTS_DEMO(n) })}</Fragment>
      ))}
    </>
  ),
  'Patrol grid': () => (
    <>
      {one('one big', { title: 'Patrol', mascot: robot('busy'), act: GRID_MIX([[4, 4]]) })}
      {one('two medium', {
        title: 'Patrol',
        mascot: robot('busy'),
        act: GRID_MIX([
          [4, 2],
          [4, 2],
        ]),
      })}
      {one('three small', {
        title: 'Patrol',
        mascot: robot('busy'),
        act: GRID_MIX([
          [2, 2],
          [2, 2],
          [2, 2],
        ]),
      })}
      {one('four small', {
        title: 'Patrol',
        mascot: robot('busy'),
        act: GRID_MIX([
          [2, 2],
          [2, 2],
          [2, 2],
          [2, 2],
        ]),
      })}
      {one('2 + 1', {
        title: 'Patrol',
        mascot: robot('busy'),
        act: GRID_MIX([
          [2, 2],
          [2, 2],
          [4, 2],
        ]),
      })}
      {one('1 + 2', {
        title: 'Patrol',
        mascot: robot('busy'),
        act: GRID_MIX([
          [4, 2],
          [2, 2],
          [2, 2],
        ]),
      })}
      {one('a lone one', { title: 'Patrol', mascot: robot('busy'), act: GRID_MIX([[2, 2]]) })}
    </>
  ),
  'Mini strip': () => (
    <>
      {one('two chips', { title: 'Patrol', mascot: robot('busy'), act: GRID_DEMO(6, [2, 2]) })}
      {one('eight chips', { title: 'Patrol', mascot: robot('busy'), act: GRID_DEMO(12, [2, 2]) })}
      {one('crowded, +N', { title: 'Patrol', mascot: robot('busy'), act: GRID_DEMO(GRID_WORDS.length, [2, 2]) })}
    </>
  ),
  'Home zone': () => (
    <>
      {one('intake paused', { icons: [PAUSED] })}
      {one('asks you', { mascot: kitten('asks'), state: 'asks you', tone: 'you', icons: [ASKS] })}
      {one('guests', { guests: ['a', 'b', 'c', 'd', 'e'].map(n => face('robot', n)) })}
      {one('an expert', { expert: face('sage', 'sage') })}
      {one('everything', {
        icons: [PAUSED],
        guests: ['a', 'b', 'c', 'd', 'e'].map(n => face('robot', n)),
        expert: face('sage', 'sage'),
      })}
    </>
  ),
}

const LONG = 'Ships the pictures lesson migration after the reviewers settle the last should on rounding'

const LONGS: Record<string, () => ReactNode> = {
  'Long title line': () => (
    <>
      {one('nick, dot, state, slots, two buttons, ⋯', {
        title: 'Longnick the Second',
        state: 'not responding',
        tone: 'fail',
        note: '12 of 12 slots · 4 waiting for one',
        actions: ICON_ACTS,
      })}
      {one('dot busy', { state: 'working', tone: 'work', now: 'busy', actions: ICON_ACTS })}
      {one('dot ok, flashing', { state: 'working', tone: 'work', now: 'ok', loop: true, actions: ICON_ACTS })}
      {one('dot fail, flashing', { state: 'working', tone: 'work', now: 'fail', loop: true, actions: ICON_ACTS })}
    </>
  ),
  'Long state': () => (
    <>
      {one('long state, two buttons, ⋯', {
        title: 'Patrol',
        state: 'held · work-net, tasks, reviews, plugins: work-net',
        tone: 'fail',
        actions: ICON_ACTS,
      })}
    </>
  ),
  'Long act line': () => (
    <>
      {one('many ids and a wait on you', {
        act: {
          ...SPOTS_DEMO(2),
          line: 'grooming #101 · coding #97 · reviewing #90 · designing #96 · landing #88 · waits for you · answer #95, #89, #86',
        },
        state: 'working',
        tone: 'work',
      })}
    </>
  ),
  'Long spots': () => (
    <>
      {one('long spot text', { act: LONG_SPOTS })}
      {one('long say', { act: say(LONG, 'work', LONG + ' · ' + LONG, Coffee) })}
    </>
  ),
}

const LONG_SPOTS: SceneAct = {
  kind: 'node',
  id: 'long',
  line: 'spots on the stage',
  node: (
    <Spots
      spots={['Talk', 'Inbox', 'Run', 'Patrol'].map((label, i) => (
        <Spot key={label} icon={MessagesSquare} label={label} text={'Longnick the Second · ' + LONG}>
          <span className="truncate text-meta">{i % 2 ? '› patrol issue list --state open --kind bug' : LONG}</span>
        </Spot>
      ))}
      say={{ text: 'All clear', tone: 'idle' }}
    />
  ),
}

// Spots of the given sizes on the Patrol grid, heaviest first.
const GRID_MIX = (sizes: [number, number][]): SceneAct => ({
  kind: 'node',
  id: 'mix' + sizes.join('|'),
  line: 'spots on the stage',
  node: <GridSpots spots={sizes.map((size, i) => gridSpot(GRID_WORDS[i], i, sizes.length, size))} />,
})

const noop = () => {}

const ICON = 'size-7 justify-center !px-0'

// Two icon-only title buttons, each with its text as the tip, and the same two first in `⋯`.
const iconAct = (label: string, icon: ReactNode): Act => ({
  label,
  icon,
  onSelect: noop,
  button: <Cmd cmd="" title={label} icon={icon} className={ICON} onPress={noop} />,
})

const ICON_ACTS: Act[] = [
  iconAct('New issue', <Plus className="size-3.5" />),
  iconAct('Pause intake', <CirclePause className="size-3.5" />),
]

const nowS = () => Math.floor(Date.now() / 1000)

const many = <T,>(n: number, f: (i: number) => T) => Array.from({ length: n }, (_, i) => f(i))

const DEMO_TASK: TaskRow = {
  key: 'DEMO-1',
  summary: 'Retry the poster',
  status: 'In Progress',
  line: 'working',
  tone: 'work',
  planner: true,
  workers: 2,
  repos: [],
  worktrees: [],
  news: [],
  can: {},
  act: { cmd: 'ship', state: 'running' },
}

const DEMO_ACT: UserAct = { kind: 'answer', target: 'task:DEMO-1', at: nowS() }

const demoMR = (name: string, badge: string): MRRow => ({
  name,
  url: 'https://example.test/' + name,
  title: name + ' title',
  key: 'DEMO-1',
  badge,
  tone: 'work',
  sha: 'abcdef1234',
  approvals: 0,
  threads: 0,
  behind: 0,
  draft: false,
  can: {},
})

const DEMO_FRESH: IssueRow[] = [21, 22].map(id => ({
  id,
  category: 'bug',
  text: `New issue ${id}`,
  source: 'user',
  age: '1m',
  at: 1,
  state: 'new',
}))

const DEMO_OUTSIDE: SlotItem[] = [
  { id: '#101', tone: 'work', items: [101], note: 'groom' },
  { id: '#95', tone: 'you', items: [95], note: 'land' },
  // A triage batch too large for a two-row spot, which scrolls it under an edge fade.
  ...[111, 112, 113, 114, 115, 116, 117].map((n): SlotItem => ({
    id: '#' + n,
    tone: 'work',
    items: [n],
    note: 'triage',
  })),
]

// A board where every Patrol spot is live with enough to fill its alone size, and every leader and item spot too.
const everySpot = () =>
  testBoard({
    stale: true,
    state: 'stopping',
    jobs: ['MRs', 'Jira', 'CI', 'Reviews', 'Rollouts', 'Releases', 'Notes', 'Checks'].map(label => ({
      name: label.toLowerCase(),
      label,
      owner: 'patrol',
      does: [],
      state: 'running',
      every: '5m',
    })),
    sessions: [
      ...many<SessionRow>(6, i => ({
        name: `DEMO-${i + 1}`,
        kind: 'planner',
        task: `DEMO-${i + 1}`,
        state: 'running',
        since: '1m',
        epoch: nowS(),
        wind: 'saving',
      })),
      ...many<SessionRow>(2, i => ({
        name: `item:${i + 1}:coder:1`,
        kind: 'step',
        task: 'DEMO-1',
        repo: 'group/lesson',
        state: 'running',
        busy: true,
        epoch: nowS(),
      })),
    ],
    leaders: [
      {
        role: 'foreman',
        name: 'Foreknick',
        intake: true,
        slots: 0,
        used: 0,
        busy: 0,
        cards: [],
        queued: 2,
        running: true,
        next: [
          {
            kind: 'job',
            name: 'stuck',
            does: 'Looks for tasks and parts that stand still',
            start: nowS() - 10,
          },
        ],
      },
    ],
    mrs: [demoMR('lesson!41', 'CI failed'), demoMR('lesson!42', 'CI running'), demoMR('posters!7', 'CI running')],
    releases: [
      {
        name: 'lesson',
        url: 'https://example.test/lesson/tags/v1.2.0',
        title: 'v1.2.0',
        key: 'DEMO-1',
        tag: 'v1.2.0',
        pipeline: 'running',
        stage: 'running',
        prod: '',
        tone: 'work',
        can: {},
      },
    ],
    rollouts: [
      {
        id: 1,
        service: 'lesson',
        env: 'stage',
        ref: 'v1.2.0',
        status: 'deploying',
        tone: 'work',
        key: 'DEMO-1',
        checks: [],
        can: {},
      },
    ],
    devkubes: [
      {
        context: 'kind',
        namespace: 'dev-lesson',
        holder: 'DEMO-1',
        worktree: '/tmp/lesson',
        repo: 'group/lesson',
        since: nowS(),
        waiting: [{ task: 'DEMO-2', since: nowS() }],
      },
    ],
    power: {
      units: [
        { name: 'docker', on: true, managed: true, moving: 'starting', moved_at: nowS() },
        { name: 'kind', on: true, managed: true, verb: 'start', error: 'timeout', retry_at: nowS() + 300 },
      ],
    },
    mail: [{ at: nowS(), to: 'DEMO-1', task: 'DEMO-1', text: 'Review settled: two shoulds left' }],
    commands: ['ship', 'review', 'draft', 'rollout', 'refresh-mr', 'answer'].map((cmd, i) => ({
      cmd,
      target: `DEMO-${i + 1}`,
      state: i ? 'queued' : 'running',
      at: '1m',
    })),
    talk: ['issue list', 'task show DEMO-2', 'review show 7'].map((text, i) => ({
      at: nowS() - i,
      session: `DEMO-${i + 1}`,
      text,
      ...(i ? { answer: 'ok' } : {}),
    })),
    deliveries: (['steward', 'DEMO-2'] as const).map((recipient, i) => ({
      id: i + 1,
      recipient,
      member: i ? 'planner' : recipient,
      channel: i ? 'session' : 'run',
      transport: i ? 'queued' : 'delivered',
      kind: 'message',
      state: i ? 'queued' : 'delivered',
      sender: 'patrol',
      body: 'Review settled',
      at: nowS() - 60 * (i + 1),
      attempts: i ? 0 : 3,
      limit: 3,
      stuck: !i,
      history: [],
    })),
    mrevents: (
      [
        ['mr', 'linked lesson!12'],
        ['autopilot', 'lesson!12 merged'],
        ['follow', 'lesson feature rebased'],
      ] as const
    ).map(([kind, text], i) => ({ at: nowS() - i, task: 'DEMO-1', kind, text })),
    changes: ['merged a change', 'retried a CI job', 'closed a Next item', 'linked an MR'].map((text, i) => ({
      at: nowS() - i,
      text,
      tone: 'done',
    })),
    ahead: [
      { sha: 'abcdef1234', subject: 'Tweak the loop' },
      { sha: 'bcdef12345', subject: 'Trim the page' },
    ],
    steward: {
      issues: [7, 8].map(id => ({
        id,
        category: 'bug',
        text: `Pending change ${id}`,
        source: 'user',
        age: '1h',
        at: 1,
        state: 'done',
        closed_at: 600,
      })),
      pending: [7, 8],
    },
  })

// Every size of a fit, its alone size first, then widest and tallest down to its min.
const sizesOf = (s: GridSpot): [string, [number, number]][] => {
  const out: [string, [number, number]][] = []
  const { alone } = s.fit
  if (alone) out.push([`alone · ${alone[0]}×${alone[1]}`, alone])
  for (let c = s.fit.max[0]; c >= s.fit.min[0]; c--)
    for (let r = s.fit.max[1]; r >= s.fit.min[1]; r--)
      if (!alone || c !== alone[0] || r !== alone[1]) out.push([`${c}×${r}`, [c, r]])
  return out
}

// One spot on a bare stage the width of the hero's, no critter or title around it.
function SpotStage({ name, children }: { name: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1">
      <Caption>{name}</Caption>
      <div className="w-[314px] max-w-full">{children}</div>
    </div>
  )
}

const SETS: SpotSet[] = ['patrol', 'leader', 'item']

// One kind: what it shows and reads, then each size it takes and its mini chip; a size below the full one and the
// chip open the card of the full size.
function KindSizes({ kind, spot }: { kind: SpotKindKey; spot: GridSpot }) {
  const k = SPOT_KINDS[kind]
  const full = spot.fit.alone ?? spot.fit.max
  return (
    <div data-kind={kind} className="flex flex-col gap-2">
      <span className="text-12h font-medium">{k.label}</span>
      <Caption>
        {k.shows} · reads {k.reads.join(', ')}
      </Caption>
      {sizesOf(spot).map(([name, [c, r]]) => {
        const shrunk = c < full[0] || r < full[1]
        return (
          <SpotStage key={name} name={name}>
            <Peek card={shrunk ? <FullSpot spot={spot} /> : undefined} fill>
              <GridSpots spots={[{ ...spot, fit: { min: [c, r], max: [c, r], weight: 1 } }]} />
            </Peek>
          </SpotStage>
        )
      })}
      <SpotStage name="mini">
        <MiniStrip chips={[spot]} />
      </SpotStage>
    </div>
  )
}

function SpotKinds() {
  const [b] = useState(everySpot)
  const patrol = usePatrolStage(b)
  const tasks = tasksStage(b, [DEMO_TASK], DEMO_ACT, nowS())
  const item = useTaskStage(b, DEMO_TASK, DEMO_TASK.key)
  const pool = new Map<string, GridSpot>()
  const spots = [
    leaderRunSpot(b, 'foreman'),
    leaderNextSpot(b, 'foreman', nowS()),
    ...patrol.spots,
    ...tasks.spots,
    ...item.spots,
    spotOf('inbox', <InboxSpot fresh={DEMO_FRESH} />),
    spotOf('outside', <OutsideSpot items={DEMO_OUTSIDE} />),
    deputySpot({
      level: '1',
      levels: [],
      today_tokens: 0,
      judging: [7, 8].map(item => ({ ask: item, item, title: 'Demo issue', approver: 'sage', since: nowS() })),
    }),
    spotOf(
      'desk',
      <Spot icon={SPOT_KINDS.desk.icon} label="Desk">
        <Crowd faces={[face('step', 'item:7:reviewer:1'), face('step', 'item:8:reviewer:1')]} />
      </Spot>,
    ),
    macSpot({
      battery: { percent: 18, left: 25 },
      low_power: true,
      sleep: 'runs',
      holders: [{ process: 'cmux', cause: 'cmux', since: nowS() - 36 * 60 }],
    }),
  ]
  for (const s of spots) if (s && !pool.has(s.key)) pool.set(s.key, s)
  return (
    <div className="flex flex-col gap-6">
      {SETS.map(set => (
        <div key={set} data-set={set} className="flex flex-col gap-4">
          <span className="text-body font-semibold">
            {set} set · {SET_MEMBERS[set].join(', ')}
          </span>
          {spotSet(set).map(k => {
            const spot = pool.get(k)
            return spot && <KindSizes key={k} kind={k} spot={spot} />
          })}
        </div>
      ))}
    </div>
  )
}

const SCENES: Record<string, (fixture: Fixture) => ReactNode> = {
  Reactions: () => <ReactionsDemo />,
  Events: () => <HeroEvents />,
  Cast: () => <CastBlock />,
  'Helper tiles': fixture => <TilesDemo fixture={fixture} />,
  'Patrol acts': () => (
    <>
      <Act name="query (simulated jobs)">
        <QueryDemo />
      </Act>
      {PATROL_ACTS.map(([name, act, mood, state]) => (
        <Act key={name} name={name}>
          <PatrolDemo act={act} mood={mood} {...(state ? { state, tone: 'idle' as const } : {})} />
        </Act>
      ))}
    </>
  ),
  'View acts': () =>
    VIEW_DEMOS.flatMap(d =>
      d.acts.map(([name, act]) => (
        <Act key={d.view + name} name={`${d.view} · ${name}`}>
          <Hero act={act} mascot={() => d.mascot} title={d.title} actions={[]} {...demoState(d.view, name, act)} />
        </Act>
      )),
    ),
  ...STATES,
  ...LIGHT_STATES,
  ...LAYOUTS,
  ...LONGS,
  'Spot kinds': () => <SpotKinds />,
  'Steward acts': () => (
    <>
      {STEWARD_ACTS.map(([name, act]) => (
        <Act key={name} name={name}>
          <StewardHero act={act} />
        </Act>
      ))}
    </>
  ),
}

export function Heroes({ title, names, fixture = 'default' }: { title: string; names: string[]; fixture?: Fixture }) {
  const items = names.flatMap(n => HERO_ITEMS.filter(i => i.name === n))
  return (
    <KitSection names={items.map(i => i.name)} id={'kit-heroes-' + title.toLowerCase()} title={title} fixed flush>
      {items.map(i => (
        <Item key={i.name} {...i}>
          {SCENES[i.name]?.(fixture)}
        </Item>
      ))}
    </KitSection>
  )
}
