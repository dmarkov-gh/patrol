import {
  Bot,
  Check,
  FolderGit2,
  HardHat,
  LayoutList,
  MessageSquareText,
  PawPrint,
  Play,
  RefreshCw,
  Rows3,
  ScanEye,
  Ship,
  Square,
  Star,
  Ticket,
} from 'lucide-react'
import { useContext, useRef, useState, type ReactNode } from 'react'

import { Cmd, OpenBtn, type CmdProps } from '../../ui/cmd'
import { CommandBlock } from '../../ui/command-block'
import { AgentAsk } from '../../app/agent-ask'
import { AskReply } from '../../ui/ask-reply'
import { AskSheet } from '../../ui/ask-sheet'
import { DeskMenu } from '../../ui/desk'
import { Meta } from '../../rows/parts'
import { ChatLaunch, ChatLaunchPanel, type BrowserMode, type NameField } from '../../ui/chat-launch'
import { Blocks, QuestionAnswer } from '../../features/bus'
import { OutcomeToast } from '../../features/events'
import { reposChatBlock } from '../../features/tasks'
import { Timeline } from '../../live/timeline'
import { Banter } from '../../ui/banter'
import { Md } from '../../ui/chat'
import { Composer } from '../../ui/composer'
import { CostChip, CostPanel } from '../../ui/cost-chip'
import { totalsRows, type Totals } from '../../lib/cards'
import { useNow } from '../../lib/store'
import { DiffPane, DiffView } from '../../ui/diff'
import { PanelContext } from '../../lib/route'
import { FileList } from '../../ui/file-list'
import { Fields, type Field } from '../../ui/fields'
import { Fold } from '../../ui/fold'
import { LabelRow } from '../../ui/label-row'
import { LivePageButton } from '../../ui/live-page'
import { CountBadge, IntakeMark } from '../../app/header'
import { Age, ActLine, CtxMark, Dot, Kbd, RowAge, Tag, TypeIcon, Until, WideMark } from '../../ui/marks'
import { Menu, type MenuItem } from '../../ui/menu'
import { ModeToggle } from '../../ui/mode-toggle'
import { MoveBlock, MoveFrame } from '../../ui/move-block'
import { Switch } from '../../ui/switch'
import { TabStrip } from '../../ui/tab-strip'
import { type Crumb, HeadChips, PageHead, PageMenuContext } from '../../ui/page-head'
import { RecordLink } from '../../ui/record-link'
import { RecordLinks, RecordPeekCard } from '../../ui/record-links'
import { RemoteChats } from '../../ui/remote-chats'
import { Ring } from '../../ui/ring'
import { BottomFade, TopFade, useEdges } from '../../ui/scroll-fade'
import { Empty, Section } from '../../ui/section'
import { UploadThumbs } from '../../ui/uploads'
import { Viewer } from '../../ui/viewer'
import { Pane, WRow, WideGrid, Widget } from '../../ui/widget'
import { frozenStep } from '../../features/issues'
import { DEMO_PAIRS } from '../../fixtures/land-shots'
import { RunControl } from '../leader/run-control'
import { CONTROL_SECTIONS, type Fixture } from '../../features/page'
import {
  CODER_CHAT,
  DEMO_ASK,
  DEMO_ASK_DECISION,
  DEMO_ASK_SHOTS,
  DEMO_ASK_TEXT,
  DEMO_ASK_URL,
  demoShotUrl,
  DEMO_ATTACHMENTS,
  DEMO_SHOTS,
  DEMO_BLOCKS,
  DEMO_APPROVAL_ASK,
  DEMO_COMMAND,
  DEMO_DIFF,
  DEMO_ISSUE_ASK,
  DEMO_ISSUE_ASK_LAND,
  DEMO_QUESTION,
  KIT_EVENTS,
} from './fixtures'
import { Caption, Item, KitSection, KitColumn } from './item'
import { KIT_PARTS, useKitPart, type KitDemo, type KitPart } from './lazy-parts'
import { ChatOpen, chatLock } from '../task/chat-open'
import { PlannerQuestion } from '../task/planner-ask'
import { NextBlock, OpenItem } from '../task/next'

import type { ChatLaunch as ChatLaunchInfo } from '../../api/roster'
import type { RecordView, SessionRow, TaskItem } from '../../api/web'
import type { PlannerAsk, TaskRow, Tone } from '../../lib/types'

const noop = () => {}

const NEXT_ITEMS: TaskItem[] = [
  { id: 1, kind: 'plain', text: 'Check the retry budget on stage', state: 'open' },
  {
    id: 2,
    kind: 'rollout',
    env: 'stage',
    service: 'pictures',
    part: 'pictures',
    text: 'pictures on stage',
    state: 'open',
  },
  { id: 3, kind: 'plain', text: 'Ask the lesson owners about the proto', state: 'done', closed_by: 'user' },
  { id: 4, kind: 'plain', text: 'Backfill the old posters', state: 'dropped', closed_by: 'planner' },
]

const DEMO_TASK: TaskRow = {
  key: 'DEMO-103',
  summary: 'Fix the failed pipeline',
  status: 'In Progress',
  line: 'parts',
  stage: 'parts',
  tone: 'work',
  planner: false,
  workers: 0,
  repos: [],
  worktrees: [],
  news: [],
  can: { 'task-chat': true },
}

const ASKING_TASK: TaskRow = {
  ...DEMO_TASK,
  key: 'DEMO-102',
  summary: 'Ask the user before a prod tag',
  line: 'asks you',
  tone: 'you',
}

const TICK_TASK: TaskRow = {
  ...DEMO_TASK,
  line: 'tick Next item',
  stage: 'release',
  tone: 'you',
  you: true,
  hold: ['Next item #1, tick or drop it: Check the retry budget on stage'],
}

const icon = 'size-3.5'

const KIT_REPOS = ['acme/core', 'acme/lesson', 'acme/pictures']
const LONG_REPO = 'acme/platform/services/lesson-reconciliation-gateway-with-a-very-long-name'

const DEMO_LAUNCH: ChatLaunchInfo = {
  model: 'opus',
  effort: 'high',
  models: ['sonnet', 'opus'],
  efforts: ['medium', 'high', 'xhigh'],
  mcp: ['browser', 'tracker'],
  skills: ['task-new', 'task-start', 'task-chat', 'research', 'incident', 'rollout-check', 'chat-done', 'review-mr'],
  browser: 'cmux',
}
const TONES: Tone[] = ['work', 'you', 'fail', 'done', 'claude', 'idle', 'accent']

const PLANNER_ASK: PlannerAsk = {
  id: 1,
  at: Math.floor(Date.now() / 1000) - 300,
  question: 'Tag now, or wait for the lesson?',
  options: [
    { key: 'tag', label: 'Tag now', action: '' },
    { key: 'wait', label: 'Wait for the lesson', action: '' },
    {
      key: 'split',
      label: 'Split the release: tag the API now, ship the lesson part after the migration lands',
      action: '',
    },
  ],
}

const LONG_ASK: PlannerAsk = {
  ...PLANNER_ASK,
  id: 2,
  question: [
    'Which way should the retry budget move to the new delivery pipeline?',
    'Today the poster service counts attempts on its own, the export reads a shared setting and the lesson report never retries. Moving all three at once means a failed job can stay queued for up to ten minutes before it is marked failed.',
    'The lesson part is not merged yet. Waiting for it keeps one release for both services but holds the poster fix for about two days.',
    'Pick one, or say what else to check.',
  ].join('\n\n'),
}

function QuestionMenuDemo() {
  const [near, setNear] = useState<DOMRect>()
  const anchor = useRef<HTMLDivElement>(null)
  return (
    <div ref={anchor}>
      <Press label="Open the menu" onPress={() => setNear(anchor.current?.getBoundingClientRect())} />
      {near && (
        <DeskMenu
          title={`${ASKING_TASK.key} ${ASKING_TASK.summary}`}
          meta={<Meta items={['Planner', 'asks you']} />}
          near={near}
          body={<Md breaks>{LONG_ASK.question}</Md>}
          items={[
            ...LONG_ASK.options.map((o, n) => ({ label: o.label, letter: 'abc'[n], onSelect: noop })),
            { label: 'Drop', letter: 'd', tone: 'fail', confirm: 'Drop the part?', onSelect: noop },
            { label: 'Answer in your own words…', letter: 'w', tone: 'idle', onSelect: noop },
          ]}
          onClose={() => setNear(undefined)}
        />
      )}
    </div>
  )
}

function AskSheetDemo() {
  const [open, setOpen] = useState(false)
  return (
    <PanelContext.Provider value>
      <Press label="Open the sheet" onPress={() => setOpen(true)} />
      {open && <AskSheet t={ASKING_TASK} ask={LONG_ASK} onClose={() => setOpen(false)} />}
    </PanelContext.Provider>
  )
}

// An open ChatLaunch popover drawn in place, its picks live.
function PanelDemo({
  launch,
  browser,
  modes,
  files,
  resume,
  browsers,
  name,
  repos,
  picked: initial,
}: {
  launch: ChatLaunchInfo
  browser?: BrowserMode
  modes?: string[]
  files?: string[]
  resume?: boolean
  browsers?: BrowserMode[]
  name?: NameField
  repos?: string[]
  picked?: string[]
}) {
  const [picked, setPicked] = useState(initial ?? [])
  const [fresh, setFresh] = useState(false)
  const [mode, setMode] = useState(modes?.[0] ?? '')
  const [web, setWeb] = useState<BrowserMode>(browser ?? 'none')
  const [model, setModel] = useState(launch.model)
  const [effort, setEffort] = useState(launch.effort)
  const [typed, setTyped] = useState('')
  return (
    <div className="w-[min(26rem,100%)] rounded-xl border border-line bg-panel p-3 shadow-2xl shadow-black/20">
      <ChatLaunchPanel
        launch={launch}
        modes={modes}
        mode={mode}
        onMode={setMode}
        browser={browser && web}
        onBrowser={setWeb}
        browsers={browsers}
        name={name}
        nameValue={typed}
        onName={setTyped}
        repos={repos}
        picked={picked}
        onPick={setPicked}
        model={model}
        effort={effort}
        onModel={setModel}
        onEffort={setEffort}
        resume={resume}
        fresh={fresh}
        onFresh={setFresh}
        files={files}
        onCancel={noop}
        onStart={noop}
      />
    </div>
  )
}

function SwitchDemo() {
  const [on, setOn] = useState(true)
  return (
    <Row>
      <Cell name="on, off on click">
        <Switch label="Motion" on={on} onChange={setOn} />
      </Cell>
      <Cell name="off">
        <Switch label="Motion" on={false} onChange={noop} />
      </Cell>
      <Cell name="inert">
        <Switch label="Motion" on onChange={noop} disabled />
      </Cell>
    </Row>
  )
}

const DEMO_COST: Totals = { tokens: 259_000, minutes: 15, rounds: 4, asked: 0, wait: 0, experts: {} }
const DEMO_EXPERTS = { sage: { steps: 2, tokens: 5_000, minutes: 2 }, lead: { steps: 1, tokens: 1_000, minutes: 1 } }

// A chip in its head chip; `openFor` seconds of an open ask, its wait running on the clock.
function CostDemo({ stats, openFor }: { stats: Totals; openFor?: number }) {
  const now = useNow(1000) / 1000
  const [at] = useState(() => Date.now() / 1000 - (openFor ?? 0))
  const shown = openFor ? { ...stats, asked: 1, asks: [{ id: 1, at, wait: 0, open: true }] } : stats
  return (
    <span className="inline-flex rounded-md bg-hover px-2 py-0.5 text-meta text-mute">
      <CostChip stats={shown} now={now} />
    </span>
  )
}

const LONG_ERROR = 'git fetch failed: could not read from the remote repository\n'.repeat(12)
const TOAST_REPO = { label: 'acme/lesson' }

type Toast = { cmd: string; error?: string; target?: { label: string; href?: string }; initial?: boolean }

const TOASTS: [string, Toast][] = [
  ['a linked issue', { cmd: 'issue-retry', error: 'not stopped', target: { label: '#42', href: '#/issues/issue/42' } }],
  [
    'a linked task',
    { cmd: 'task-resume', error: 'not stopped', target: { label: 'DEMO-103', href: '#/task/DEMO-103' } },
  ],
  [
    'a linked MR',
    { cmd: 'merge', error: 'pipeline is not green', target: { label: 'pictures!12', href: '#/reviews' } },
  ],
  ['an unlinked target', { cmd: 'repo-sync', error: 'checkout is dirty', target: TOAST_REPO }],
  ['no target', { cmd: 'power', error: 'docker did not answer' }],
  ['no error', { cmd: 'repo-sync', target: TOAST_REPO }],
  ['a long error, cut to one line', { cmd: 'repo-sync', error: LONG_ERROR, target: TOAST_REPO }],
  ['a long error, open and scrolling', { cmd: 'repo-sync', error: LONG_ERROR, target: TOAST_REPO, initial: true }],
]

function ToastDemo({ cmd, error, target, initial = false }: Toast) {
  const [open, setOpen] = useState(initial)
  return (
    <div className="w-full max-w-[356px] min-w-0 rounded-lg border border-line bg-panel p-4 text-body shadow-lg shadow-black/20">
      <OutcomeToast
        outcome={{ id: cmd, cmd, error, ok: false, at: 0 }}
        target={target ?? null}
        open={open}
        onToggle={() => setOpen(o => !o)}
      />
    </div>
  )
}

function Cell({ name, children }: { name: string; children: ReactNode }) {
  return (
    <div className="flex flex-col items-start gap-1">
      {children}
      <Caption>{name}</Caption>
    </div>
  )
}

const Row = ({ children }: { children: ReactNode }) => (
  <div className="flex flex-wrap items-start gap-3">{children}</div>
)

// A Cmd never runs its command here: onPress takes the click.
const Press = (p: Omit<CmdProps<''>, 'cmd'>) => <Cmd cmd="" onPress={noop} {...p} />

function Cmds({ long }: { long: boolean }) {
  const label = long ? 'Stop the worker and save its card' : 'Stop'
  const stop = { icon: <Square className={icon + ' fill-current'} />, label }
  return (
    <>
      <Row>
        <Cell name="rest">
          <Press {...stop} />
        </Cell>
        <Cell name="armed">
          <Press {...stop} confirm="End its sessions now?" armed />
        </Cell>
        <Cell name="busy">
          <Press {...stop} busy />
        </Cell>
        <Cell name="inert">
          <Press {...stop} inert title="patrol stopping" />
        </Cell>
      </Row>
      <Row>
        <Cell name="md">
          <Press {...stop} size="md" />
        </Cell>
        <Cell name="outline you">
          <Press {...stop} tone="you" outline />
        </Cell>
        <Cell name="icon only">
          <Press icon={<Star className={icon} />} title="Pin" />
        </Cell>
      </Row>
      <Row>
        <Cell name="no icon">
          <Press label={label} />
        </Cell>
        <Cell name="no icon, busy">
          <Press label={label} busy />
        </Cell>
      </Row>
    </>
  )
}

function Solid({ long }: { long: boolean }) {
  const start = { icon: <Play className={icon} />, label: long ? 'Start planner with the saved card' : 'Start' }
  return (
    <Row>
      <Cell name="rest">
        <Press {...start} solid tone="accent" />
      </Cell>
      <Cell name="busy">
        <Press {...start} solid tone="accent" busy />
      </Cell>
      <Cell name="inert">
        <Press {...start} solid tone="accent" inert title="steward intake paused" />
      </Cell>
    </Row>
  )
}

function Modes() {
  const [mode, setMode] = useState('pets')
  return (
    <ModeToggle
      value={mode}
      onChange={setMode}
      options={[
        ['pets', <PawPrint key="p" className="size-4" />, 'Pets'],
        ['list', <LayoutList key="l" className="size-4" />, 'List'],
        ['mini', <Rows3 key="m" className="size-4" />, 'Mini'],
      ]}
    />
  )
}

const MANY_TABS = ['Crew', 'Checks', 'Jobs', 'Pages', 'History', 'Events', 'Settings', 'Disk']

function TabStripDemo() {
  const [few, setFew] = useState('a')
  const [many, setMany] = useState('Crew')
  const [live, setLive] = useState('a')
  const [n, setN] = useState(0)
  return (
    <div className="flex w-full max-w-[430px] flex-col gap-4">
      <Cell name="few tabs">
        <div className="w-full">
          <TabStrip
            tabs={[
              { id: 'a', label: 'Activity', count: 4 },
              { id: 'b', label: 'Changes', count: 1 },
              { id: 'c', label: 'Files', count: 0 },
            ]}
            value={few}
            onChange={setFew}
          />
        </div>
      </Cell>
      <Cell name="more than fit at 430px">
        <div className="w-full">
          <TabStrip
            tabs={MANY_TABS.map((id, i) => ({ id, label: id, count: i * 3 }))}
            value={many}
            onChange={setMany}
          />
        </div>
      </Cell>
      <Cell name="counts changing">
        <div className="w-full">
          <TabStrip
            tabs={[
              { id: 'a', label: 'Jobs', count: n * 9 },
              { id: 'b', label: 'Events', count: n ? n * 100 : '' },
              { id: 'c', label: 'Asks', count: n, tone: 'you' },
            ]}
            value={live}
            onChange={setLive}
          />
        </div>
        <Press label="Bump counts" onPress={() => setN(x => x + 1)} />
      </Cell>
    </div>
  )
}

const VIEWABLE = [...DEMO_SHOTS, ...DEMO_ATTACHMENTS.filter(a => !a.local)]

const DESIGN_CRUMBS: Crumb[] = [
  { label: 'Patrol', to: ['patrol'] },
  { label: 'Critters', to: ['patrol', 'critters'] },
  { label: 'Designer', to: ['patrol', 'critters', 'designer'] },
  { label: 'Notes', to: ['patrol', 'critters', 'designer', 'notes'] },
]

const TASK_CRUMBS: Crumb[] = [
  { label: 'Patrol', to: ['patrol'] },
  { label: 'Tasks', to: ['tasks'] },
  { label: 'DEMO-101', to: ['tasks', 'DEMO-101'] },
]

// A page's own ⋯ item, from the page menu context.
const MENU_STATES: [string, MenuItem][] = [['Own menu item', { label: 'Copy link', onSelect: () => {} }]]

const ICON_CRUMBS: Crumb[] = [
  { label: 'Patrol', to: ['patrol'], icon: Bot },
  { label: 'Tasks', to: ['tasks'], icon: Ship },
  { label: 'DEMO-101', to: ['tasks', 'DEMO-101'], icon: Ticket },
]

function Viewing() {
  const [n, setN] = useState(0)
  const [phone, setPhone] = useState(false)
  const open = (onPhone: boolean) => {
    setPhone(onPhone)
    setN(1)
  }
  return (
    <Cell name="opens over the page; Esc or Close">
      <Press label="Open viewer" onPress={() => open(false)} />
      <Press label="Open on a phone" onPress={() => open(true)} />
      {n > 0 && <Viewer items={VIEWABLE} n={n} onStep={setN} onClose={() => setN(0)} phone={phone} />}
    </Cell>
  )
}

const uploads = () => [
  { file: new File([''], 'screenshot.svg'), thumb: DEMO_ATTACHMENTS[0].url },
  { file: new File([''], 'notes.md'), thumb: '' },
]

function Uploads() {
  const [rows, setRows] = useState(uploads)
  if (!rows.length) return <Press label="Add the files again" onPress={() => setRows(uploads())} />
  return (
    <UploadThumbs
      files={rows.map(r => r.file)}
      thumbs={rows.map(r => r.thumb)}
      onRemove={f => setRows(rows.filter(r => r.file !== f))}
    />
  )
}

const MARKDOWN = [
  '## Gate',
  '',
  'The gate reads each argument **before** the hook runs:',
  '',
  '- `env -S` splits once',
  '- a split flag never reaches the shell',
  '',
  '```sh',
  'env -S "a b"',
  '```',
].join('\n')

function Fades() {
  const { ref, top, bottom } = useEdges()
  const sentence = 'The gate reads each argument before the hook runs, so a split flag never reaches the shell. '
  return (
    <div className="card h-24 w-80 max-w-full overflow-hidden">
      <div ref={ref} className="h-full overflow-y-auto px-3 text-12h">
        <TopFade show={top} />
        <p>{sentence.repeat(8)}</p>
        <BottomFade show={bottom} />
      </div>
    </div>
  )
}

function demo(name: string, fixture: Fixture, demos: KitDemo[]): ReactNode {
  const long = fixture === 'long'
  switch (name) {
    case 'Cmd':
      return <Cmds long={long} />
    case 'Cmd · solid':
      return <Solid long={long} />
    case 'Cmd · tone you':
      return (
        <Row>
          <Cell name="rest">
            <Press label="Apply" confirm="Apply the files?" />
          </Cell>
          <Cell name="armed">
            <Press label="Apply" confirm="Apply the files?" tone="you" armed />
          </Cell>
          <Cell name="armed done">
            <Press label="Land" confirm="Land it on main?" tone="done" solid armed />
          </Cell>
          <Cell name="armed work">
            <Press label="Stage" confirm="Deploy branch to stage?" tone="work" armed />
          </Cell>
          <Cell name="armed untoned, safe">
            <Press label="Restart" confirm="Restart patrol?" safe armed />
          </Cell>
          <Cell name="armed untoned">
            <Press label="Drop" confirm="Drop this card?" armed />
          </Cell>
        </Row>
      )
    case 'Cmd · frozen step':
      return <Cell name="frozen: the step waits">{frozenStep(long ? 'review round 2' : 'checks')}</Cell>
    case 'Cmd · run control':
      return (
        <Row>
          <Cell name="auto, running">
            <RunControl target="7" held={false} />
          </Cell>
          <Cell name="auto, held">
            <RunControl target="7" held />
          </Cell>
          <Cell name="manual, started">
            <RunControl target="7" run="start" held={false} />
          </Cell>
          <Cell name="manual, stopped">
            <RunControl target="7" run="stop" held />
          </Cell>
          <Cell name="held for a breakage">
            <RunControl target="7" held blocked="Held: waits for breakage #104 to land" />
          </Cell>
        </Row>
      )
    case 'Menu':
      return (
        <Cell name="closed; click to open">
          <Menu
            items={[
              { label: 'Copy key', icon: <Check className="size-4" />, copy: 'DEMO-101' },
              { label: 'Stop', onSelect: noop },
              { label: 'Merge', tone: 'done', confirm: 'Squash and merge?', onSelect: noop },
              { label: 'Force stop', tone: 'fail', confirm: 'End its sessions now?', onSelect: noop },
              { label: 'DEMO-101', info: true },
            ]}
          />
        </Cell>
      )
    case 'ModeToggle':
      return <Modes />
    case 'TabStrip':
      return <TabStripDemo />
    case 'Switch':
      return <SwitchDemo />
    case 'Tip':
      return (
        <Cell name="hover or focus">
          <Tag title={'#12 · sage · answers one question\n\nShould the gate split env -S arguments?'}>sage</Tag>
        </Cell>
      )
    case 'Composer':
      return (
        <div className="flex flex-col gap-4">
          <Composer
            draft="kit:composer"
            label="Write to planner"
            placeholder="a note"
            onSend={() => Promise.resolve(true)}
            actions={d => <Cmd cmd="" size="md" label="Other" inert={d.empty} title="A button beside Send" />}
          />
          <Cell name="locked: the reason is the placeholder and the title of Send">
            <div className="w-full">
              <Composer
                draft="kit:composer-locked"
                label="Write to planner"
                disabled={chatLock({ chat: 'chat-DEMO-111' })}
                onSend={() => Promise.resolve(true)}
              />
            </div>
          </Cell>
        </div>
      )
    case 'PlannerQuestion':
      return (
        <div className="flex flex-col gap-4">
          <Cell name="planner running">
            <div className="w-full">
              <PlannerQuestion taskKey="DEMO-102" ask={PLANNER_ASK} live />
            </div>
          </Cell>
          <Cell name="planner not running">
            <div className="w-full">
              <PlannerQuestion taskKey="DEMO-102" ask={PLANNER_ASK} />
            </div>
          </Cell>
          <Cell name="Your move menu">
            <div className="w-full">
              <PlannerQuestion taskKey="DEMO-102" ask={PLANNER_ASK} onWrite={noop} />
            </div>
          </Cell>
          <Cell name="research chat open">
            <div className="w-full">
              <PlannerQuestion taskKey="DEMO-102" ask={PLANNER_ASK} locked={chatLock({ chat: 'chat-DEMO-102' })} />
            </div>
          </Cell>
          <Cell name="question menu of the desk">
            <QuestionMenuDemo />
          </Cell>
          <Cell name="sheet of Lookout">
            <AskSheetDemo />
          </Cell>
        </div>
      )
    case 'CommandBlock':
      return (
        <div className="flex max-w-[430px] flex-col gap-4">
          <Cell name="a dir and a long command">
            <div className="w-full">
              <CommandBlock {...DEMO_COMMAND} />
            </div>
          </Cell>
          <Cell name="no dir">
            <div className="w-full">
              <CommandBlock command="make check" />
            </div>
          </Cell>
        </div>
      )
    case 'Blocks':
      return (
        <div className="flex max-w-[430px] flex-col gap-4">
          <Cell name="every block, the meta footer with six files">
            <div className="w-full">
              <Blocks blocks={DEMO_BLOCKS} />
            </div>
          </Cell>
          <Cell name="a free question with a reply option">
            <div className="w-full">
              <QuestionAnswer question={DEMO_QUESTION} send={() => Promise.resolve(true)} />
            </div>
          </Cell>
        </div>
      )
    case 'CostChip':
      return (
        <div className="flex max-w-[430px] flex-col gap-4">
          <Cell name="usage: hover or click opens the panel">
            <CostDemo stats={DEMO_COST} />
          </Cell>
          <Cell name="with experts">
            <CostDemo stats={{ ...DEMO_COST, experts: DEMO_EXPERTS }} />
          </Cell>
          <Cell name="an open ask: its wait still grows">
            <CostDemo stats={DEMO_COST} openFor={125} />
          </Cell>
          <Cell name="the panel, open">
            <div className="w-full rounded-xl border border-line bg-panel p-3 shadow-2xl shadow-black/20">
              <CostPanel rows={totalsRows({ ...DEMO_COST, asked: 2, wait: 300, experts: DEMO_EXPERTS }, 0)} />
            </div>
          </Cell>
        </div>
      )
    case 'OutcomeToast':
      return (
        <div className="flex max-w-[430px] flex-col gap-4">
          {TOASTS.map(([name, toast]) => (
            <Cell key={name} name={name}>
              <ToastDemo {...toast} />
            </Cell>
          ))}
        </div>
      )
    case 'AgentAsk':
      return (
        <div className="flex max-w-[430px] flex-col gap-4">
          <Cell name="a command to run">
            <div className="w-full">
              <AgentAsk ask={DEMO_ASK} />
            </div>
          </Cell>
          <Cell name="text only">
            <div className="w-full">
              <AgentAsk ask={DEMO_ASK_TEXT} />
            </div>
          </Cell>
          <Cell name="about the page · url">
            <div className="w-full">
              <AgentAsk ask={DEMO_ASK_URL} />
            </div>
          </Cell>
          <Cell name="about the page · shots">
            <div className="w-full">
              <AgentAsk ask={DEMO_ASK_SHOTS} shotUrl={demoShotUrl} />
            </div>
          </Cell>
          <Cell name="a decision · options">
            <div className="w-full">
              <AgentAsk ask={DEMO_ASK_DECISION} />
            </div>
          </Cell>
          <Cell name="issue ask · before code">
            <div className="w-full">
              <AgentAsk ask={DEMO_ISSUE_ASK} />
            </div>
          </Cell>
          <Cell name="issue ask · after land">
            <div className="w-full">
              <AgentAsk ask={DEMO_ISSUE_ASK_LAND} />
            </div>
          </Cell>
          <Cell name="your approval">
            <div className="w-full">
              <AgentAsk ask={DEMO_APPROVAL_ASK} approval />
            </div>
          </Cell>
        </div>
      )
    case 'AskReply':
      return (
        <div className="flex max-w-[430px] flex-col gap-4">
          <Cell name="an agent ask">
            <div className="w-full">
              <AskReply id={DEMO_ASK.id} to="the agent" />
            </div>
          </Cell>
          <Cell name="an issue ask">
            <div className="w-full">
              <AskReply id={DEMO_ISSUE_ASK.id} to="the steward" />
            </div>
          </Cell>
          <Cell name="in a menu row · clicks stay inside">
            <div
              role="menuitem"
              tabIndex={-1}
              className="w-full cursor-pointer rounded-lg px-2.5 py-1.5 hover:bg-hover"
              onClick={noop}
              onKeyDown={noop}
            >
              <AskReply id={DEMO_ASK_TEXT.id} to="the agent" />
            </div>
          </Cell>
        </div>
      )
    case 'ChatLaunch':
      return (
        <div className="flex flex-col gap-4">
          <Cell name="closed">
            <ChatLaunch cmd="chat" label="Chat" icon={<MessageSquareText className={icon} />} launch={DEMO_LAUNCH} />
          </Cell>
          <Cell name="open with a browser and modes">
            <PanelDemo
              launch={DEMO_LAUNCH}
              browser="none"
              modes={['', '/task-new', '/research', '/incident']}
              files={['_work/DEMO-103/task.md']}
            />
          </Cell>
          <Cell name="open without them: an agent’s chat">
            <PanelDemo launch={{ ...DEMO_LAUNCH, files: ['_work/_agents/designer/notes.md'], browser: 'none' }} />
          </Cell>
          <Cell name="open with an old conversation: the Continue / Fresh choice, Continue picked">
            <PanelDemo
              launch={{ ...DEMO_LAUNCH, files: ['_work/_agents/designer/notes.md'], browser: 'none' }}
              resume
            />
          </Cell>
          <Cell name="open with a name field and two browsers: the worktree chat">
            <PanelDemo
              launch={{ ...DEMO_LAUNCH, files: ['_work/_agents/coder/notes.md'], browser: 'none' }}
              browser="none"
              browsers={['none', 'cmux']}
              name={{ label: 'Branch', placeholder: 'generated' }}
            />
          </Cell>
          <Cell name="open with a repo pick, none picked: Start inert, the Repos chat">
            <PanelDemo
              launch={{ ...DEMO_LAUNCH, files: ['_work/_agents/coder/notes.md'], browser: 'none' }}
              browser="none"
              browsers={['none', 'cmux']}
              name={{ label: 'Branch', placeholder: 'generated' }}
              repos={KIT_REPOS}
            />
          </Cell>
          <Cell name="open with a repo pick, two picked">
            <PanelDemo
              launch={{ ...DEMO_LAUNCH, files: ['_work/_agents/coder/notes.md'], browser: 'none' }}
              browser="none"
              browsers={['none', 'cmux']}
              name={{ label: 'Branch', placeholder: 'generated' }}
              repos={KIT_REPOS}
              picked={[KIT_REPOS[0], KIT_REPOS[2]]}
            />
          </Cell>
          <Cell name="open with a repo pick, a long repo name">
            <PanelDemo
              launch={{ ...DEMO_LAUNCH, files: ['_work/_agents/coder/notes.md'], browser: 'none' }}
              repos={[...KIT_REPOS, LONG_REPO]}
              picked={[LONG_REPO]}
            />
          </Cell>
          <Cell name="inert: the coder’s chat is open, the Repos chat">
            <ChatLaunch
              cmd="repos-chat"
              label="Repos chat"
              iconOnly
              icon={<FolderGit2 className={icon} />}
              launch={DEMO_LAUNCH}
              repos={KIT_REPOS}
              inert
              title={reposChatBlock({ sessions: [CODER_CHAT] })}
            />
          </Cell>
          <Cell name="inert: patrol stopping">
            <ChatLaunch
              cmd="chat"
              label="Chat"
              icon={<MessageSquareText className={icon} />}
              launch={DEMO_LAUNCH}
              inert
              title="patrol stopping"
            />
          </Cell>
        </div>
      )
    case 'ChatOpen':
      return (
        <div className="flex flex-col gap-4">
          <Cell name="closed: launched from its popover">
            <ChatOpen taskKey="DEMO-103" t={DEMO_TASK} />
          </Cell>
          <Cell name="open: Focus, and Close on a second click">
            <ChatOpen taskKey="DEMO-103" t={{ ...DEMO_TASK, chat: 'chat-DEMO-103', can: {} }} />
          </Cell>
          <Cell name="refused while the planner runs">
            <ChatOpen taskKey="DEMO-103" t={{ ...DEMO_TASK, planner: true, can: {} }} />
          </Cell>
        </div>
      )
    case 'Dot':
      return (
        <Row>
          {TONES.map(t => (
            <Cell key={t} name={t}>
              <Dot tone={t} pulse={t === 'work'} />
            </Cell>
          ))}
        </Row>
      )
    case 'Nav marks':
      return (
        <Row>
          {(
            [
              [Ship, { n: 10, tone: 'fail' }, true, 'failing · intake on'],
              [ScanEye, { n: 4, tone: 'you' }, false, 'waits for you · paused'],
              [HardHat, null, true, 'nothing waits · intake on'],
            ] as const
          ).map(([Icon, bd, on, name]) => (
            <Cell key={name} name={name}>
              <span className="relative m-2 flex text-mute">
                <Icon className="size-5" />
                <IntakeMark on={on} corner />
                {bd && <CountBadge bd={bd} corner />}
              </span>
            </Cell>
          ))}
        </Row>
      )
    case 'TypeIcon':
      return (
        <Row>
          {TONES.slice(0, 4).map(t => (
            <Cell key={t} name={t}>
              <TypeIcon icon={Star} tone={t} title={t} />
            </Cell>
          ))}
        </Row>
      )
    case 'Tag':
      return (
        <Row>
          <Tag>mute</Tag>
          {TONES.map(t => (
            <Tag key={t} tone={t}>
              {t}
            </Tag>
          ))}
          <Tag mono>DEMO-101</Tag>
        </Row>
      )
    case 'Age': {
      const now = Math.floor(Date.now() / 1000)
      return (
        <Row>
          {[10, 300, 7200, 200000].map(s => (
            <Age key={s} epoch={now - s} className="text-time text-faint" />
          ))}
          <Cell name="Until">
            <Until epoch={now + 7200} className="text-time text-faint" />
          </Cell>
          <Cell name="RowAge from a time">
            <RowAge ts={now - 300} className="text-time text-faint" />
          </Cell>
          <Cell name="RowAge from a text">
            <RowAge text="3 days" className="text-time text-faint" />
          </Cell>
        </Row>
      )
    }
    case 'CtxMark':
      return (
        <Row>
          <Cell name="near the limit">
            <CtxMark ctx={90} />
          </Cell>
          <Cell name="planner near the clear">
            <CtxMark ctx={75} planner />
          </Cell>
        </Row>
      )
    case 'ActLine':
      return (
        <Row>
          <Cell name="running">
            <ActLine act={{ cmd: 'stop', state: 'running' }} />
          </Cell>
          <Cell name="failed">
            <ActLine act={{ cmd: 'stop', state: 'failed', error: 'no session' }} />
          </Cell>
          <Cell name="done, kept">
            <ActLine act={{ cmd: 'stop', state: 'done' }} keepDone />
          </Cell>
        </Row>
      )
    case 'WideMark':
      return (
        <Cell name="beside what opens wide">
          <WideMark />
        </Cell>
      )
    case 'OpenBtn':
      return <OpenBtn href="#" />
    case 'OpenLivePage':
      return (
        <Row>
          <Cell name="up">
            <LivePageButton issue={7} page={{ state: 'up', url: '#' }} />
          </Cell>
          <Cell name="up, icon">
            <LivePageButton issue={7} page={{ state: 'up', url: '#' }} iconOnly />
          </Cell>
          <Cell name="down">
            <LivePageButton issue={7} page={{ state: 'down', reason: 'over the limit of 2 live pages' }} />
          </Cell>
          <Cell name="starting">
            <LivePageButton issue={7} page={{ state: 'starting' }} />
          </Cell>
          <Cell name="failed">
            <LivePageButton issue={7} page={{ state: 'failed', reason: 'the port is taken' }} />
          </Cell>
        </Row>
      )
    case 'Kbd':
      return (
        <Row>
          <Kbd>⌘K</Kbd>
          <Kbd>Esc</Kbd>
        </Row>
      )
    case 'Ring':
      return (
        <Row>
          {(
            [
              [0.4, 'accent'],
              [1, 'fail'],
              [0.7, 'mute'],
            ] as const
          ).map(([fraction, tone]) => (
            <Cell key={tone} name={tone}>
              <Ring fraction={fraction} tone={tone} />
            </Cell>
          ))}
        </Row>
      )
    case 'RemoteChats': {
      const chat = (name: string, profile: string, title: string, bridge?: string): SessionRow => ({
        name,
        profile,
        kind: 'chat',
        state: 'running',
        remote: true,
        title,
        bridge,
      })
      const title = long ? 'Research why the gateway retries every reconciliation request twice' : 'Research'
      const chats = [chat('chat-DEMO-101', 'work', title, 'session_demo'), chat('chat-1', 'patrol', 'new chat')]
      if (long) chats.push(chat('chat-2', 'work', 'review !42'), chat('chat-3', 'work', 'incident'))
      return (
        <div className="max-w-md">
          <RemoteChats sessions={chats} />
        </div>
      )
    }
    case 'Section':
      return (
        <div className="max-w-md">
          <Section id="kit-demo-section" title="Section" count={2}>
            <Empty compact>
              {long ? 'Nothing waits for the steward, and nothing is due to run today.' : 'Nothing here.'}
            </Empty>
          </Section>
        </div>
      )
    case 'MoveBlock': {
      const at = Math.floor(Date.now() / 1000) - 300
      const critter = { kind: 'steward', name: 'steward' }
      const text = long ? 'Land the change with the reload, or send it back with what to fix first?' : 'Land it?'
      return (
        <div className="flex max-w-md flex-col gap-3">
          <Cell name="asks you, with its age">
            <div className="w-full">
              <MoveBlock critter={critter} nick="Steward" head="asks you" at={at}>
                <p className="text-body leading-relaxed break-words">{text}</p>
              </MoveBlock>
            </div>
          </Cell>
          <Cell name="waits for you, no age">
            <div className="w-full">
              <MoveBlock critter={critter} mood="waits" nick="Steward" head="waits for you">
                <p className="text-body leading-relaxed break-words">The issue is stopped.</p>
              </MoveBlock>
            </div>
          </Cell>
          <Cell name="bare, inside a frame of the page">
            <MoveFrame className="w-full">
              <MoveBlock bare critter={critter} nick="Planner" head="asks you" at={at}>
                <p className="text-body leading-relaxed break-words">{text}</p>
              </MoveBlock>
            </MoveFrame>
          </Cell>
        </div>
      )
    }
    case 'Banter':
      return (
        <div className="flex max-w-md flex-col gap-3">
          <Cell name="a box on top, the newest row first">
            <div className="w-full">
              <Banter
                id="kit-demo-banter"
                count={2}
                composer={
                  <Composer draft="kit:banter" label="Write to the steward" onSend={() => Promise.resolve(true)} />
                }
                empty="No comments."
              >
                <li className="text-body">{long ? 'Rework it: the split loses a quoted argument.' : 'Rework it.'}</li>
                <li className="text-body">Filed.</li>
              </Banter>
            </div>
          </Cell>
          <Cell name="loading, then empty">
            <div className="w-full">
              <Banter id="kit-demo-banter-loading" count={0} loading="Loading the comments" empty="No comments." />
              <Banter id="kit-demo-banter-empty" count={0} empty="No comments." />
            </div>
          </Cell>
        </div>
      )
    case 'NextBlock':
      return (
        <div className="flex max-w-md flex-col gap-3">
          <Cell name="open and a rollout item">
            <div className="w-full">
              <NextBlock taskKey="DEMO-101" items={NEXT_ITEMS} canEdit />
            </div>
          </Cell>
          <Cell name="held by the planner">
            <div className="w-full">
              <NextBlock taskKey="DEMO-102" items={[NEXT_ITEMS[0]]} canEdit={false} />
            </div>
          </Cell>
          <Cell name="closing done, closing dropped, rollout armed">
            <ul className="card w-full py-1">
              <OpenItem taskKey="DEMO-101" it={{ ...NEXT_ITEMS[0], id: 11 }} canEdit closing="done" onClosing={noop} />
              <OpenItem
                taskKey="DEMO-101"
                it={{ ...NEXT_ITEMS[0], id: 12 }}
                canEdit
                closing="dropped"
                onClosing={noop}
              />
              <OpenItem taskKey="DEMO-101" it={NEXT_ITEMS[1]} canEdit showArmed onClosing={noop} />
            </ul>
          </Cell>
          <Cell name="closed shown among the open ones">
            <div className="w-full">
              <NextBlock taskKey="DEMO-103" items={NEXT_ITEMS} canEdit showClosed />
            </div>
          </Cell>
          <Cell name="a done task, its Release held">
            <div className="w-full">
              <NextBlock t={TICK_TASK} taskKey="DEMO-117" items={NEXT_ITEMS} canEdit />
            </div>
          </Cell>
          <Cell name="a task closed in Jira">
            <div className="w-full">
              <NextBlock t={{ ...TICK_TASK, closed: true }} taskKey="DEMO-118" items={[NEXT_ITEMS[0]]} canEdit />
            </div>
          </Cell>
        </div>
      )
    case 'Widget':
      return (
        <div className="flex max-w-2xl flex-col gap-3">
          <WideGrid>
            <Widget title="Widget" count={2} span={6}>
              <WRow
                tone="work"
                refText="DEMO-101"
                title={long ? 'Gate env -S arguments across the whole hook chain' : 'Gate env -S'}
                right="working"
              />
              <WRow tone="you" refText="DEMO-102" title="Split the release" right="asks you" />
            </Widget>
            <Pane title="Pane" count={1} className="h-[15.5rem] grow basis-56">
              <WRow tone="done" refText="DEMO-103" title="Fix the failed pipeline" right="landed" />
            </Pane>
          </WideGrid>
        </div>
      )
    case 'PageHead':
      return (
        <div className="card flex max-w-xl flex-col gap-1 px-3 pt-1">
          <PageHead
            crumbs={DESIGN_CRUMBS}
            title="Design walk"
            meta={
              <HeadChips
                items={[
                  'DEMO-101',
                  'pictures',
                  <Tag key="state" tone="work">
                    working
                  </Tag>,
                ]}
              />
            }
          />
          <PageHead crumbs={TASK_CRUMBS} title="Three levels" />
          <PageHead icon={Star} title="No crumbs" crumbs={[]} />
          <div className="w-56">
            <PageHead crumbs={ICON_CRUMBS} lead={<span>core</span>} title="Overflowing: crumbs shrink to icons" />
          </div>
          {MENU_STATES.map(([title, item]) => (
            <PageMenuContext.Provider key={title} value={[item]}>
              <PageHead
                crumbs={TASK_CRUMBS}
                title={title}
                acts={[
                  {
                    label: 'Refresh',
                    icon: <RefreshCw className="size-4" />,
                    onSelect: () => {},
                    button: (
                      <button
                        type="button"
                        title="Refresh"
                        aria-label="Refresh"
                        className="flex size-7 cursor-pointer items-center justify-center rounded-lg text-mute hover:bg-hover hover:text-fg"
                      >
                        <RefreshCw className="size-3.5" />
                      </button>
                    ),
                  },
                ]}
              />
            </PageMenuContext.Provider>
          ))}
        </div>
      )
    case 'Viewer':
      return <Viewing />
    case 'DiffView':
      return (
        <div className="flex min-w-0 flex-col gap-4">
          <PanelContext.Provider value={false}>
            <Cell name="DiffView">
              <div className="w-full min-w-0">
                <DiffView diff={DEMO_DIFF} />
              </div>
            </Cell>
            <Cell name="bare, inside a row">
              <div className="w-full min-w-0">
                <DiffView diff={DEMO_DIFF} bare />
              </div>
            </Cell>
          </PanelContext.Provider>
          <PanelContext.Provider value>
            <Cell name="file list, Lookout">
              <div className="w-full min-w-0">
                <DiffView diff={DEMO_DIFF} />
              </div>
            </Cell>
          </PanelContext.Provider>
          <Cell name="DiffPane, Bridge">
            <div className="flex w-full min-w-0">
              <DiffPane diff={DEMO_DIFF} />
            </div>
          </Cell>
        </div>
      )
    case 'FileList':
      return (
        <div className="flex flex-col gap-3">
          <Cell name="opens in place; the last one is sending">
            <FileList items={DEMO_ATTACHMENTS} onView={noop} />
          </Cell>
          <Cell name="routed links">
            <FileList items={DEMO_ATTACHMENTS} link={() => '#'} onView={noop} />
          </Cell>
          <Cell name="pairs of shots: four, then Show more">
            <FileList items={DEMO_PAIRS} onView={noop} />
          </Cell>
        </div>
      )
    case 'UploadThumbs':
      return (
        <Cell name="Remove drops a file">
          <Uploads />
        </Cell>
      )
    case 'Md':
      return (
        <div className="card max-w-md px-3 py-2">
          <Md className="text-body">{MARKDOWN}</Md>
        </div>
      )
    case 'ScrollFade':
      return (
        <Cell name="scroll: the fade follows the hidden edge">
          <Fades />
        </Cell>
      )
    case 'Timeline':
      return (
        <Row>
          <Cell name="default">
            <div className="card max-w-md overflow-hidden">
              <Timeline
                filter={{ task: 'DEMO-101' }}
                fixed={fixture === 'empty' || fixture === 'loading' ? [] : KIT_EVENTS}
                loading={fixture === 'loading'}
              />
            </div>
          </Cell>
          <Cell name="bar at 430px">
            <div className="card w-[430px] max-w-full overflow-hidden">
              <Timeline
                filter={{ task: 'DEMO-101' }}
                fixed={KIT_EVENTS}
                families="kit:timeline:family"
                filters={<span className="inline-flex h-6 flex-none items-center px-1.5 text-12 text-mute">Agent</span>}
              />
            </div>
          </Cell>
        </Row>
      )
    case 'Fold': {
      const sentence = 'The gate reads each argument before the hook runs, so a split flag never reaches the shell. '
      const text = sentence.repeat(long ? 24 : 14)
      const boxes = [
        ['plain', 'card px-3 py-2.5'],
        ['tinted', 'bg-t-soft ring-t t-accent rounded-xl px-3 py-2.5'],
      ]
      return (
        <Row>
          {boxes.map(([name, cls]) => (
            <Cell key={name} name={name}>
              <div className={cls + ' w-80 max-w-full'}>
                <Fold>
                  <p className="text-12h">{sentence}</p>
                </Fold>
                <div className="mt-3">
                  <Fold>
                    <p className="text-12h">{text}</p>
                  </Fold>
                </div>
              </div>
            </Cell>
          ))}
        </Row>
      )
    }
    case 'Empty':
      return (
        <div className="card max-w-sm">
          <Empty>Nothing here.</Empty>
        </div>
      )
    case 'RecordLink': {
      const at = Math.floor(Date.now() / 1000) - 7200
      const sref = (table: string, id: string) => ({ table, column: 'name', id })
      const run: RecordView = {
        table: 'area_run',
        id: '4',
        owner: 'agents',
        fields: [
          { name: 'area', type: 'TEXT', value: 'renovator' },
          { name: 'kind', type: 'TEXT', value: 'deep' },
          {
            name: 'result',
            type: 'TEXT',
            value: long ? 'a long result text that wraps over two lines and is then clamped by the card' : 'ok',
          },
          { name: 'started', type: 'INTEGER', value: at },
          { name: 'tokens', type: 'INTEGER', value: 48200 },
          { name: 'session', type: 'TEXT', value: 'area:renovator:4', ref: sref('session', 'area:renovator:4') },
        ],
        in: [{ table: 'delivery', column: 'taken_by_run', total: 2, refs: [] }],
      }
      const step: RecordView = {
        table: 'item_step',
        id: '12872',
        owner: 'items',
        fields: [
          { name: 'item', type: 'INTEGER', value: 1422, ref: { table: 'item', column: 'id', id: '1422' } },
          { name: 'step', type: 'TEXT', value: 'code' },
          { name: 'role', type: 'TEXT', value: 'coder' },
          { name: 'round', type: 'INTEGER', value: 1 },
          { name: 'result', type: 'TEXT', value: 'done' },
          { name: 'started', type: 'INTEGER', value: at },
        ],
        in: [{ table: 'event', column: 'step', total: 14, refs: [] }],
      }
      const delivery: RecordView = {
        table: 'delivery',
        id: '1',
        owner: 'bus',
        fields: [
          { name: 'kind', type: 'TEXT', value: 'question' },
          { name: 'transport', type: 'TEXT', value: 'queued' },
          {
            name: 'blocks',
            type: 'json',
            value: { text: { markdown: 'Which branch should the fix land on?' }, question: { text: 'Which one?' } },
          },
          { name: 'cause_event', type: 'INTEGER', value: 4021, ref: { table: 'event', column: 'seq', id: '4021' } },
          { name: 'about_run', type: 'INTEGER', value: 11, ref: { table: 'area_run', column: 'id', id: '11' } },
          { name: 'taken_by_run', type: 'INTEGER', value: 12, ref: { table: 'area_run', column: 'id', id: '12' } },
          { name: 'last_error', type: 'TEXT', value: 'no session' },
        ],
        in: [{ table: 'delivery', column: 'reply_to', total: 2, refs: [] }],
      }
      return (
        <div className="flex max-w-md flex-col gap-4">
          <Cell name="D1: the Peek card of a delivery, its cause linked to the event record">
            <div className="flex flex-col gap-2">
              <RecordLink kind="delivery" id={1} bare href="#" />
              <div className="w-80 rounded-xl border border-line bg-panel p-3 text-12">
                <RecordPeekCard rec={delivery} />
              </div>
            </div>
          </Cell>
          <Cell name="run 4: the Peek card of a record, hover or focus shows it">
            <div className="flex flex-col gap-2">
              <RecordLink kind="run" id={4} bare href="#" />
              <div className="w-80 rounded-xl border border-line bg-panel p-3 text-12">
                <RecordPeekCard rec={run} />
              </div>
            </div>
          </Cell>
          <Cell name="step 12872: the same card for an item_step">
            <div className="flex flex-col gap-2">
              <RecordLink kind="step" id={12872} bare href="#" />
              <div className="w-80 rounded-xl border border-line bg-panel p-3 text-12">
                <RecordPeekCard rec={step} />
              </div>
            </div>
          </Cell>
          <Cell name="each kind">
            <Row>
              <RecordLink kind="delivery" id={12} href="#" />
              <RecordLink
                kind="event"
                id={340}
                href="#"
                note={long ? 'item.state.changed.after.the.long.wait' : 'job.failed'}
              />
              <RecordLink kind="subscription" id={7} href="#" />
              <RecordLink kind="message" id={5} href="#" />
              <RecordLink kind="run" id={9} href="#" />
              <RecordLink kind="step" id={5} href="#" />
            </Row>
          </Cell>
          <Cell name="with a Peek: hover or focus shows kind, state and age">
            <RecordLink kind="delivery" id={12} href="#" state="delivered" at={at} />
          </Cell>
          <Cell name="inside a prose line: no kind label">
            <p className="text-body">
              See <RecordLink kind="message" id={5} href="#" bare /> for the answer.
            </p>
          </Cell>
          <Cell name="above a row target">
            <div className="card relative w-full px-3 py-2 text-body hover:bg-hover">
              <a href="#/ui-kit" aria-label="Open the row" className="absolute inset-0" />
              <div>Row title</div>
              <RecordLink kind="event" id={340} href="#" note="job.failed" />
            </div>
          </Cell>
          <Cell name="deleted: no link, struck, the Peek says deleted">
            <RecordLink kind="delivery" id={12} href="#" deleted />
          </Cell>
        </div>
      )
    }
    case 'RecordLinks': {
      const ref = (table: string, column: string, id: string) => ({ table, column, id })
      const rec: RecordView = {
        table: 'area_run',
        id: '4',
        owner: 'agents',
        fields: [
          { name: 'id', type: 'INTEGER', value: 4 },
          { name: 'session', type: 'TEXT', value: 'area:renovator:4', ref: ref('session', 'name', 'area:renovator:4') },
        ],
        in: (
          [
            ['delivery', 'taken_by_run'],
            ['delivery', 'about_run'],
            ['delivery', 'cause_subscription'],
            ['event', 'step'],
            ['item_artifact', 'step'],
            ['item_finding', 'step'],
          ] as const
        ).map(([table, column], i) => ({
          table,
          column,
          total: long ? 14 : 2,
          refs: i === 0 ? [ref(table, column, '12'), ref(table, column, '9')] : [ref(table, column, '5')],
        })),
      }
      return (
        <div className="flex max-w-md flex-col gap-4">
          <Cell name="a record’s links out and in at 430px; Show more N while a group holds more">
            <div className="w-full max-w-[430px]">
              <RecordLinks id="kit-record-links" rec={rec} />
            </div>
          </Cell>
          <Cell name="the same links in a narrow column, as inside a record fold">
            <div className="w-full max-w-[430px] pl-6">
              <RecordLinks id="kit-record-links-narrow" rec={rec} />
            </div>
          </Cell>
        </div>
      )
    }
    case 'LabelRow':
      return (
        <div className="card flex max-w-md flex-col py-1 text-12">
          <LabelRow label="Name" className="px-4 py-1.5">
            <span className="font-mono">demo.local</span>
          </LabelRow>
          <LabelRow label="Ends" className="px-4 py-1.5">
            12 Mar · in 90d
          </LabelRow>
          <LabelRow label="Error" className="px-4 py-1.5">
            <span className="text-fail">
              the listener could not start: another process already holds the address the entry asks for
            </span>
          </LabelRow>
        </div>
      )
    case 'Fields': {
      const at = Math.floor(Date.now() / 1000)
      const payload = JSON.stringify({
        task: 'DEMO-101',
        steps: Array.from({ length: long ? 24 : 12 }, (_, i) => ({ id: i, state: 'done', attempt: 1 })),
      })
      const base: Field[] = [
        { key: 'id', value: 12 },
        { key: 'state', value: 'delivered' },
        { key: 'cause', value: null, ref: { kind: 'event', id: 340, href: '#' } },
        { key: 'created_at', value: at - 7200, time: true },
        { key: 'payload', value: payload },
        { key: 'note', value: '' },
        { key: 'meta', value: {} },
        { key: 'closed_by', value: null },
      ]
      const demos: [string, string, Field[]][] = [
        ['a record with refs, times and a payload', 'kit-fields-record', base],
        ['every field empty: only Show empty N', 'kit-fields-empty', base.slice(5)],
        [
          'a ref to a deleted record',
          'kit-fields-deleted',
          [{ key: 'cause', value: null, ref: { kind: 'delivery', id: 9, deleted: true } }],
        ],
      ]
      return (
        <div className="flex max-w-md flex-col gap-4">
          {demos.map(([name, id, fields]) => (
            <Cell key={id} name={name}>
              <div className="w-full">
                <Fields id={id} fields={fields} />
              </div>
            </Cell>
          ))}
        </div>
      )
    }
    default:
      for (const d of demos) {
        const node = d(name, fixture)
        if (node != null) return node
      }
      return undefined
  }
}

const OWN: KitPart<KitDemo[]> = { load: () => Promise.resolve([]), loaded: [] }

// The family whose demos a section draws; a section left out draws only the demos above.
const SECTION_PART: Record<string, KitPart<KitDemo[]>> = {
  shared: KIT_PARTS.leaders,
  issues: KIT_PARTS.leaders,
  foreman: KIT_PARTS.leaders,
  reviews: KIT_PARTS.leaders,
  scene: KIT_PARTS.task,
  parts: KIT_PARTS.task,
  lists: KIT_PARTS.task,
  widgets: KIT_PARTS.patrol,
  bodies: KIT_PARTS.patrol,
  areas: KIT_PARTS.patrol,
  repos: KIT_PARTS.patrol,
  'instructions-blocks': KIT_PARTS.patrol,
  pins: KIT_PARTS.patrol,
  'team-blocks': KIT_PARTS.team,
}

function ControlSection({ s, fixture }: { s: (typeof CONTROL_SECTIONS)[number]; fixture: Fixture }) {
  const demos = useKitPart(SECTION_PART[s.id] ?? OWN)
  return (
    <KitSection names={s.items.map(i => i.name)} id={'kit-' + s.id} title={s.title} flush>
      {s.items.map(i => (
        <Item key={i.name} {...i}>
          {demo(i.name, fixture, demos)}
        </Item>
      ))}
    </KitSection>
  )
}

export function Controls({ fixture, sections }: { fixture: Fixture; sections: string[] }) {
  const { item } = useContext(KitColumn)
  return (
    <>
      {CONTROL_SECTIONS.filter(s => sections.includes(s.id) && (!item || s.items.some(i => i.name === item))).map(s => (
        <ControlSection key={s.id} s={s} fixture={fixture} />
      ))}
    </>
  )
}
