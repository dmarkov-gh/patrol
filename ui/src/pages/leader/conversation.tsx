import clsx from 'clsx'
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from 'react'

import { useAnchorFlash } from '../../app/hooks'
import { Blocks, isUserMessage } from '../../features/bus'
import { areaFileUrl, getAreaBanter, sayArea } from '../../lib/api'
import { kilo } from '../../lib/cards'
import { fullPhone } from '../../lib/entry'
import { memberOf } from '../../lib/roster'
import { href, openWideAt, useAnchor, usePanel, useRoute } from '../../lib/route'
import { Meta, Refs, ToneText } from '../../rows/parts'
import { HEAD_SLOT, MemberHead } from '../../scene/critter'
import { Md, type MessageHref } from '../../ui/chat'
import { Cmd } from '../../ui/cmd'
import { DiffView } from '../../ui/diff'
import { CommandBlock } from '../../ui/command-block'
import { Composer } from '../../ui/composer'
import { FileList } from '../../ui/file-list'
import { Fold } from '../../ui/fold'
import { Age, Dot } from '../../ui/marks'
import { Empty, Section } from '../../ui/section'
import { RecordLink, recordHref } from '../../ui/record-link'
import { RecordPeek } from '../../ui/record-links'
import { Viewer } from '../../ui/viewer'
import { FLASH } from '../../ui/widget'
import { banterOrder, newest, ShowMore, useWindow, type ReadWindow } from '../../ui/windowed-list'
import { AreaCritter, KIND_TEXT, runView } from '../areas/areas'

import type { Message, Run } from '../../api/area'
import type { AreaReset, BanterEntry, BanterPage } from '../../api/web'
import type { AreaCard, Attachment, Diff, Said } from '../../lib/types'

// An event a leader page shows in its Banter at its time: `lead` fills the head slot.
export type TalkEvent = { key: string; at: number; lead: ReactNode; body: ReactNode }

type Turn = { at: number; msg?: Message; run?: Run; said?: Said; reset?: AreaReset; ev?: TalkEvent }

function EventTurn({ e }: { e: TalkEvent }) {
  return (
    <li className="flex items-start gap-2">
      <Slot>{e.lead}</Slot>
      <div className="min-h-5 min-w-0 flex-1 text-12 leading-5 break-words">
        {e.body}
        <Age epoch={e.at} className="ml-2 text-time text-faint" />
      </div>
    </li>
  )
}

function ResetTurn({ r }: { r: AreaReset }) {
  const by = r.by === 'user' ? 'you' : (memberOf(r.by)?.nick ?? r.by)
  return (
    <li className="flex items-center gap-2 text-time text-mute">
      <span className="h-px min-w-3 flex-1 bg-line" />
      <span className="max-w-full text-center break-words">
        context reset by {by}
        <Age epoch={r.at} className="ml-2 text-faint" />
      </span>
      <span className="h-px min-w-3 flex-1 bg-line" />
    </li>
  )
}

// A message the agent `from` sent the user, as a turn of a list; `to` links the sender's name to the message's place.
export const messageTurn = (from: string, agent: string, s: Said, to?: string) => (
  <MessageSaid key={s.id} agent={agent} from={from} s={s} to={to} />
)

// A message the agent `from` sent the user: its head in the slot, a dot beside it while unread; Read marks it read, a read one is muted.
function MessageSaid({ agent, from, s, to }: { agent: string; from: string; s: Said; to?: string }) {
  const open = s.state === 'open'
  const kind = memberOf(agent)?.kind
  return (
    <li id={'said-' + s.id} className={clsx('flex items-start gap-2', !open && 'opacity-60')}>
      <Slot>
        {kind ? <MemberHead kind={kind} name={agent} tone={open ? 'you' : undefined} /> : <Dot tone="idle" />}
        {open && (
          <span className="absolute top-0 right-0">
            <Dot tone="you" />
          </span>
        )}
      </Slot>
      <div className="min-w-0 flex-1 text-body leading-snug">
        <div className="min-h-4 text-12 leading-4">
          {to ? (
            <a href={to} className="font-medium hover:underline">
              {from}
            </a>
          ) : (
            <span className="font-medium">{from}</span>
          )}
          <span className="mx-1 text-mute">→</span>
          <span className="font-medium">You</span>
          <span className="ml-2 text-label tracking-wide text-mute uppercase">message</span>
          {!open && <span className="ml-2 text-time text-mute">read</span>}
          <Age epoch={s.at} className="ml-2 text-time text-faint" />
        </div>
        <Blocks blocks={s.blocks} fallback={s.text} time={false} className="break-words" />
        {open && (
          <Cmd
            cmd="delivery-read"
            args={{ ids: [s.id] }}
            label="Read"
            title="Mark the message read"
            track={false}
            className="mt-1"
          />
        )}
      </div>
    </li>
  )
}

// A delivery the agent sent the user, with how they answered it.
function SaidTurn({ c, s }: { c: AreaCard; s: Said }) {
  if (isUserMessage(s.kind)) return <MessageSaid agent={c.area.agent} from={c.area.name} s={s} />
  return (
    <li id={'said-' + s.id} className="flex items-start gap-2">
      <Slot>
        <AreaCritter area={c.area} busy={false} head tone={s.state === 'open' ? 'you' : undefined} />
      </Slot>
      <div className="min-w-0 flex-1 text-body leading-snug">
        <div className="min-h-4 text-12 leading-4">
          <span className="font-medium">{c.area.name}</span>
          <span className="ml-2 text-label tracking-wide text-mute uppercase">ask</span>
          <span className="ml-2">
            <ToneText tone={s.state === 'open' ? 'you' : 'idle'}>
              {s.state === 'open' ? 'waits for you' : s.state}
            </ToneText>
          </span>
          <Age epoch={s.at} className="ml-2 text-time text-faint" />
        </div>
        <Blocks blocks={s.blocks} fallback={s.text} time={false} className="break-words" />
        {s.command && !s.blocks?.commands?.length && <CommandBlock command={s.command} dir={s.dir} />}
        {s.answer && <div className="mt-1 break-words whitespace-pre-wrap text-mute">{s.answer}</div>}
      </div>
    </li>
  )
}

function Slot({ children }: { children: ReactNode }) {
  return (
    <span style={HEAD_SLOT} className="relative flex flex-none items-center justify-center">
      {children}
    </span>
  )
}

function Author({ author }: { author: string }) {
  const kind = memberOf(author)?.kind
  if (author === 'user') return <MemberHead kind="user" name="you" />
  if (kind) return <MemberHead kind={kind} name={author} />
  return <span className="size-2 rounded-full bg-mute" />
}

const filesOf = (m: Message): Attachment[] =>
  (m.files ?? []).map((f, k) => ({
    kind: f.kind === 'image' ? 'image' : 'doc',
    url: areaFileUrl(m.id, k + 1),
    name: f.name,
  }))

function MessageTurn({
  m,
  onView,
  messageHref,
}: {
  m: Message
  onView: (items: Attachment[], n: number) => void
  messageHref: MessageHref
}) {
  const user = m.author === 'user'
  return (
    <li
      id={'message-' + m.id}
      className="flex items-start gap-2 rounded-md transition-colors data-[flash]:bg-accent/10 motion-reduce:transition-none"
    >
      <Slot>
        <Author author={m.author} />
      </Slot>
      <div className="min-w-0 flex-1 text-body leading-snug">
        <div className="min-h-4 text-12 leading-4">
          <span className="font-medium">{user ? 'You' : m.author}</span>
          <span className="ml-2 font-mono text-time text-mute">Q{m.id}</span>
          <Age epoch={m.at} className="ml-2 text-time text-faint" />
          {!m.run && <span className="ml-2 text-label tracking-wide text-mute uppercase">queued</span>}
        </div>
        <Fold>
          <Blocks
            blocks={m.blocks}
            fallback={m.body}
            messageHref={messageHref}
            time={false}
            className="text-body leading-snug"
          />
        </Fold>
        <FileList items={filesOf(m)} onView={onView} />
      </div>
    </li>
  )
}

const docDiff = (patch: string): Diff => ({
  repo: '',
  branch: '',
  base: '',
  scope: 'branch',
  commits: [],
  dirty: false,
  untracked: [],
  patch,
})

function Outcome({ run: r }: { run: Run }) {
  const route = useRoute()
  const openDiff = () => openWideAt(route.length ? route : ['tasks'], 'run-' + r.id)
  const o = r.outcome
  const issues = o.issues ?? []
  const instructions = o.instructions ?? []
  const asks = o.asks ?? []
  const sent = o.sent ?? []
  const actions = o.actions ?? []
  const errors = o.errors ?? []
  const mono = 'font-mono text-accent hover:underline'
  const parts: ReactNode[] = [
    issues.length > 0 && (
      <span key="i">
        filed{' '}
        {issues.map((id, n) => (
          <span key={id}>
            {n > 0 && ', '}
            <a href={href('issues', 'issue', String(id))} className={mono}>
              #{id}
            </a>
          </span>
        ))}
      </span>
    ),
    instructions.length > 0 && (
      <span key="w">
        instruction{' '}
        {instructions.map((id, n) => (
          <span key={id}>
            {n > 0 && ', '}
            <a href={href('patrol', 'instructions') + '#instruction-' + id} className={mono}>
              #{id}
            </a>
          </span>
        ))}
      </span>
    ),
    asks.length > 0 && (
      <span key="a">
        asked <span className="font-mono">{asks.map(id => '#' + id).join(', ')}</span>
      </span>
    ),
    sent.length > 0 && (
      <span key="s">
        wrote to <span className="font-mono">{sent.join(', ')}</span>
      </span>
    ),
    o.doc_commit && (
      <span key="d">
        docs <span className={mono}>{o.doc_commit.slice(0, 9)}</span>
      </span>
    ),
    ...actions.map((line, n) => (
      <span key={'a' + n}>
        <Refs text={line} />
      </span>
    )),
  ]
  if (!parts.some(Boolean) && !errors.length) return null
  return (
    <div className="mt-1 flex flex-col gap-0.5">
      <Meta items={parts} />
      {o.doc_diff && (
        <Fold>
          <DiffView diff={docDiff(o.doc_diff)} bare onFile={fullPhone() ? undefined : openDiff} />
        </Fold>
      )}
      {errors.map((e, n) => (
        <div key={n} className="t-fail tone text-12 leading-snug break-words">
          {e}
        </div>
      ))}
    </div>
  )
}

function RunTurn({ c, run: r, messageHref }: { c: AreaCard; run: Run; messageHref: MessageHref }) {
  const view = runView(r)
  const open = !r.ended
  const endTone = view.tone === 'idle' ? undefined : view.tone
  const out = r.output
  return (
    <li id={'run-' + r.id} className="flex items-start gap-2">
      <Slot>
        <AreaCritter area={c.area} busy={open} head tone={open ? 'work' : endTone} />
      </Slot>
      <div className="min-w-0 flex-1 text-body leading-snug">
        <div className="min-h-4 text-12 leading-4">
          <span className="font-medium">{c.area.name}</span>
          <span className="ml-2 text-label tracking-wide text-mute uppercase">{KIND_TEXT[r.kind] ?? r.kind}</span>
          <span className="ml-2">
            <ToneText tone={view.tone}>{view.text}</ToneText>
          </span>
          <Age epoch={r.started} className="ml-2 text-time text-faint" />
        </div>
        {(out.report || out.answer) && (
          <Fold>
            {out.report && (
              <div className="break-words">
                <Refs text={out.report} messageHref={messageHref} />
              </div>
            )}
            {out.answer && (
              <Md breaks messageHref={messageHref} className="mt-1 text-body">
                {out.answer}
              </Md>
            )}
          </Fold>
        )}
        <Outcome run={r} />
        <Meta
          items={[
            !!r.tokens && kilo(r.tokens) + ' tokens',
            !!r.minutes && r.minutes + ' min',
            <RecordLink
              key="rec"
              kind="run"
              id={r.id}
              bare
              href={recordHref('area_run', r.id)}
              card={<RecordPeek table="area_run" id={String(r.id)} />}
            />,
          ]}
        />
      </div>
    </li>
  )
}

// The newest window of the card's messages, runs and sent deliveries: the banter's first page, in hand.
export function seedOf(c: AreaCard): BanterPage | undefined {
  if (!c.window) return undefined
  const entries: BanterEntry[] = [
    ...(c.messages ?? []).map(message => ({
      key: 'message:' + message.id,
      ts: message.at,
      kind: 'message',
      id: message.id,
      message,
    })),
    ...(c.runs ?? []).map(run => ({ key: 'run:' + run.id, ts: run.started, kind: 'run', id: run.id, run })),
    ...(c.sent ?? []).map(said => ({ key: 'said:' + said.id, ts: said.at, kind: 'said', id: said.id, said })),
  ]
  return { entries: entries.sort(newest).slice(0, c.window), total: c.talk ?? 0, window: c.window }
}

// The banter entry a `message-N`, `run-N` or `said-N` anchor names.
export function banterAnchor(anchor: string) {
  const m = /^(message|run|said)-(\d+)$/.exec(anchor)
  return m ? { kind: m[1], id: Number(m[2]) } : undefined
}

// What the agent's card says changed in its banter: a run settling, a message taken, a delivery answered.
const stampOf = (c: AreaCard) =>
  [
    ...(c.runs ?? []).map(r => `r${r.id}:${r.ended ?? ''}:${r.result ?? ''}`),
    ...(c.messages ?? []).map(m => `m${m.id}:${m.run ?? ''}`),
    ...(c.sent ?? []).map(s => `s${s.id}:${s.state}`),
    c.talk,
  ].join(' ')

// Set around a Conversation that fills a desk's Banter column.
export const BanterColumn = createContext(false)

// The box to write to the area on top, then the window of its messages and runs, the newest first; `read` stands in for the route.
export function Conversation({
  c,
  id,
  fixed = true,
  flush = true,
  overview,
  className,
  read,
  headless,
  events = [],
}: {
  c: AreaCard
  id: string
  fixed?: boolean
  flush?: boolean
  overview?: boolean
  className?: string
  read?: ReadWindow
  headless?: boolean // no Banter head: a tab body whose tab already says it
  events?: TalkEvent[]
}) {
  const panel = usePanel()
  const tight = panel || overview
  const [view, setView] = useState<{ items: Attachment[]; n: number } | null>(null)
  const route = useRoute()
  const agent = c.area.agent
  const readRoute = useCallback<ReadWindow>((before, signal) => getAreaBanter(agent, before, signal), [agent])
  const link = banterAnchor(useAnchor())
  const win = useWindow<BanterEntry>({
    scope: agent,
    stamp: stampOf(c),
    read: read ?? readRoute,
    order: banterOrder,
    want: link && (e => e.kind === link.kind && e.id === link.id),
    beyond: link && (e => e.kind === link.kind && e.id < link.id),
    seed: seedOf(c),
  })
  const unfold = useCallback(() => id, [id])
  useAnchorFlash(unfold, !!link && win.ready && !win.missed)
  const [kind, linked] = [link?.kind, link?.id]
  useEffect(() => {
    if (kind && linked && win.missed) location.replace(recordHref(kind === 'run' ? 'area_run' : 'delivery', linked))
  }, [kind, linked, win.missed])
  const from = win.hidden > 0 ? (win.entries.at(-1)?.ts ?? 0) : 0
  const shown: Turn[] = [
    ...win.entries.map(e => ({ at: e.ts, msg: e.message, run: e.run, said: e.said })),
    ...(c.resets ?? []).filter(r => r.at >= from).map(reset => ({ at: reset.at, reset })),
    ...events.filter(e => e.at >= from).map(ev => ({ at: ev.at, ev })),
  ].sort((a, b) => b.at - a.at)
  const held = win.entries.flatMap(e => (e.kind === 'message' ? [e.id] : []))
  const oldest = Math.min(...held)
  // A Q-id is a link when its message is held or may sit in a page not loaded yet: between the agent's first message and the oldest held.
  const messageHref: MessageHref = n =>
    held.includes(n) || (win.hidden > 0 && n < oldest && n >= (c.oldest ?? Infinity))
      ? href(...route) + '#message-' + n
      : undefined
  const column = useContext(BanterColumn)
  const list = useRef<HTMLUListElement>(null)
  // In the column each turn is a stop of the desk's arrows.
  useLayoutEffect(() => {
    if (!column) return
    for (const li of list.current?.children ?? []) {
      li.setAttribute('data-record-row', '')
      li.setAttribute('tabindex', '-1')
    }
  })
  // Show more is disabled while it reads and drops the focus: the first turn it brings takes it.
  const tail = useRef<Element>(null)
  useLayoutEffect(() => {
    const last = tail.current
    if (!last || win.busy) return
    tail.current = null
    const to = last.nextElementSibling ?? last
    if (to instanceof HTMLElement) to.focus()
  })
  const showMore = () => {
    if (column) tail.current = list.current?.lastElementChild ?? null
    win.more()
  }
  const toFeed = (e: KeyboardEvent) => {
    if (e.key !== 'Tab' || e.shiftKey || !(e.target instanceof HTMLTextAreaElement)) return
    const first = list.current?.firstElementChild
    if (!(first instanceof HTMLElement)) return
    e.preventDefault()
    first.focus()
  }
  const box = (
    <Composer
      draft={`agent:${c.area.agent}`}
      label={'Write to ' + c.area.name}
      tight={overview}
      inline={column}
      onSend={(text, files) => sayArea(c.area.agent, text, files)}
    />
  )
  const feed = (
    <>
      {shown.length > 0 ? (
        <ul ref={list} className={clsx('flex max-w-[60rem] flex-col gap-3 py-2.5', tight ? 'px-3' : 'px-4')}>
          {shown.map(t => {
            if (t.msg) {
              return (
                <MessageTurn
                  key={'m' + t.msg.id}
                  m={t.msg}
                  onView={(items, n) => setView({ items, n })}
                  messageHref={messageHref}
                />
              )
            }
            if (t.said) return <SaidTurn key={'s' + t.said.id} c={c} s={t.said} />
            if (t.reset) return <ResetTurn key={'x' + t.reset.at + t.reset.by} r={t.reset} />
            if (t.ev) return <EventTurn key={'e' + t.ev.key} e={t.ev} />
            return t.run && <RunTurn key={'r' + t.run.id} c={c} run={t.run} messageHref={messageHref} />
          })}
        </ul>
      ) : (
        win.ready && <Empty compact>Nothing yet.</Empty>
      )}
      {win.err && <div className={clsx('pb-2.5 text-12 text-fail', tight ? 'px-3' : 'px-4')}>{win.err}</div>}
      <ShowMore hidden={win.hidden} busy={win.busy} onShow={showMore} />
      {view && (
        <Viewer items={view.items} n={view.n} onClose={() => setView(null)} onStep={n => setView({ ...view, n })} />
      )}
    </>
  )
  if (column)
    return (
      <div id={id} role="presentation" onKeyDown={toFeed} className={clsx(FLASH, 'flex min-h-0 flex-1 flex-col')}>
        {box}
        <div data-desk-body className="min-h-0 flex-1 overflow-y-auto rounded-b-lg">
          {feed}
        </div>
      </div>
    )
  const body = (
    <>
      {box}
      {feed}
    </>
  )
  if (headless)
    return (
      <div id={id} className={clsx(FLASH, panel ? 'border-b border-line' : 'card overflow-hidden', className)}>
        {body}
      </div>
    )
  return (
    <Section
      id={id}
      title="Banter"
      count={win.ready ? win.total : (c.talk ?? 0)}
      fixed={fixed}
      flush={flush}
      overview={overview}
      className={className}
    >
      {body}
    </Section>
  )
}
