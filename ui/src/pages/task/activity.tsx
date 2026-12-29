import clsx from 'clsx'
import { Check, Eye, FileText } from 'lucide-react'
import { useContext } from 'react'

import { commentTask, deliveryFileUrl, fileHref, sharedUrl } from '../../lib/api'
import { Md } from '../../ui/chat'
import { Fold } from '../../ui/fold'
import { MemberHead } from '../../scene/critter'
import { foldRuns } from '../../live/fold'
import { useJournal } from '../../live/journal'
import { Timeline, type FeedRow } from '../../live/timeline'
import { usePanel } from '../../lib/route'
import { seenArgs } from '../../rows/items'
import { Meta, RowFrame } from '../../rows/parts'
import { Cmd } from '../../ui/cmd'
import { Age, Tag } from '../../ui/marks'
import { Composer } from '../../ui/composer'
import { FileImg } from '../../ui/file-img'
import { markShot } from '../../ui/shots'
import { actorOf, familyOf } from './actors'
import { chatLock } from './chat-open'
import { TaskFixture } from './shared'

import type { Event } from '../../api/journal'
import type { DeliveryFile } from '../../api/web'
import type { PlannerAsk, SharedFile, TaskDetail, TaskRow } from '../../lib/types'

type Item =
  | {
      kind: 'event'
      ts: number
      text: string
      tag: string
      who?: string
      fresh?: boolean
      forForeman?: boolean
    }
  | {
      kind: 'talk'
      ts: number
      text: string
      who: Speaker
      files: SharedFile[]
      // The files that rode on the delivery `message`, which the page serves by their place in the list.
      message?: number
      sent: DeliveryFile[]
      ask?: PlannerAsk
      answer?: boolean
    }

type Speaker = 'you' | 'planner' | 'chat'

const TALK: Partial<Record<string, Speaker>> = {
  comment: 'you',
  share: 'planner',
  'planner.answered': 'planner',
  'planner.asked': 'planner',
  'ask.answered': 'you',
  'chat.result': 'chat',
}
// What the journal's rows here leave to the card: the stage shows in the stepper, talk and MR news have their own rows.
const CARD_KINDS = new Set([
  'stage',
  'comment',
  'share',
  'planner.answered',
  'planner.asked',
  'ask.answered',
  'chat.result',
  'mr.changed',
])
const sender = (e: Event) => {
  const p: unknown = e.payload
  return typeof p === 'object' && p !== null ? Reflect.get(p, 'sender') : undefined
}

const ANSWER_KINDS = new Set(['planner.answered'])

const repeatsAnswer = (e: Event, detail?: TaskDetail | null) =>
  e.session === 'user' &&
  sender(e) === e.task &&
  !!detail?.journal?.some(j => ANSWER_KINDS.has(j.kind) && j.text === e.text)

// A `say` to the task's planner repeats its `comment` or `chat.result` row,
// and the planner's reply to the user repeats its `planner.answered` row.
export const fromCard = (e: Event, detail?: TaskDetail | null) =>
  CARD_KINDS.has(e.kind) ||
  (e.kind === 'say' &&
    !!e.task &&
    ((e.session === e.task && (e.actor === 'user' || sender(e) === `chat-${e.task}`)) || repeatsAnswer(e, detail)))

// `pictures!12: …` as `!12 pictures: …`.
const refFirst = (text: string) => text.replace(/^([\w./-]+)!(\d+)(?=[:\s])/, '!$2 $1')

// MR news from the card, seen ones too, marked fresh while the board still holds them unseen.
function newsOf(t?: TaskRow, detail?: TaskDetail | null): Item[] {
  const events = t?.events ?? []
  const match = (ts: number, text: string) => events.find(e => e.ts === ts && e.text === text)
  const all = detail?.news
  if (!all)
    return events.map(e => ({
      kind: 'event',
      ts: e.ts ?? 0,
      text: refFirst(e.text),
      tag: 'mr',
      who: 'patrol',
      fresh: !!e.fresh,
      forForeman: e.for_foreman,
    }))
  const listed = all.map(e => {
    const m = match(e.at, e.text)
    return {
      item: {
        kind: 'event',
        ts: e.at,
        text: refFirst(e.text),
        tag: 'mr',
        who: 'patrol',
        fresh: !!m?.fresh,
        forForeman: m?.for_foreman,
      } satisfies Item,
      m,
    }
  })
  const matched = new Set(listed.map(l => l.m))
  const missing = events
    .filter(e => e.fresh && !matched.has(e))
    .map((e): Item => ({
      kind: 'event',
      ts: e.ts ?? 0,
      text: refFirst(e.text),
      tag: 'mr',
      who: 'patrol',
      fresh: true,
      forForeman: e.for_foreman,
    }))
  return [...listed.map(l => l.item), ...missing]
}

// The MR news and the notes with their files, newest first; the rest of the history is the journal's, in Timeline.
export function items(t?: TaskRow, detail?: TaskDetail | null): Item[] {
  const shared = detail?.shared ?? []
  const talk: Item[] = (detail?.journal ?? []).flatMap((e): Item[] => {
    const who = TALK[e.kind]
    if (!who) return []
    const asked = e.kind === 'planner.asked'
    const answer = e.kind === 'ask.answered'
    const sent = e.files ?? []
    const files =
      e.kind === 'planner.answered' || e.kind === 'chat.result' || asked || answer || sent.length
        ? []
        : shared.filter(f => f.who === who && f.at === e.at)
    const ask = asked ? detail?.asks?.find(a => a.at === e.at) : undefined
    if (asked && !ask?.answered) return []
    return [
      { kind: 'talk', ts: e.at, text: ask?.question ?? e.text, who, files, message: e.message, sent, ask, answer },
    ]
  })
  return [...newsOf(t, detail), ...talk].sort((a, b) => b.ts - a.ts)
}

const tagOf = (it: Item) => (it.kind === 'talk' ? 'comment' : it.tag)

const runKey = (it: Item) => (it.kind === 'talk' ? '' : it.tag + '\0' + (it.who ?? ''))

// Runs of more than three entries of one kind by one actor fold to their first three, unless one is fresh.
export const folded = (list: Item[], open: Set<number>) =>
  foldRuns(list, open, runKey, it => it.kind === 'event' && !!it.fresh)

// What the Activity tab counts: its card items and the journal's events shown beside them.
export function useActivityCount(t: TaskRow | undefined, taskKey: string, detail: TaskDetail | null) {
  const feed = useJournal({ task: taskKey })
  const list = items(t, detail)
  return {
    total: list.length + feed.events.filter(e => !fromCard(e, detail)).length,
    unseen: list.filter(it => it.kind === 'event' && it.fresh).length,
  }
}

type Shown = { url: string; name: string; image: boolean }

// The task's shared files and the delivery's of a talk row: images inline, the rest as links.
function Files({ taskKey, it }: { taskKey: string; it: Extract<Item, { kind: 'talk' }> }) {
  const shown: Shown[] = [
    ...it.files.map(f => ({
      url: sharedUrl(taskKey, f.name),
      name: f.name.replace(/^\d+-(you|planner)-/, ''),
      image: !!f.image,
    })),
    ...it.sent.map((f, n) => ({
      url: deliveryFileUrl(it.message ?? 0, n + 1),
      name: f.name,
      image: f.kind === 'image',
    })),
  ]
  if (!shown.length) return null
  return (
    <div className="flex flex-wrap items-center gap-2 pt-1">
      {shown.map(({ url, name, image }) => {
        return image ? (
          <a
            key={url}
            ref={markShot({ kind: 'image', url, name })}
            href={fileHref(url)}
            target="_blank"
            rel="noreferrer"
            title={name}
            className="relative z-10"
          >
            <FileImg src={url} alt={name} className="h-20 max-w-40 rounded-md border border-line object-cover" />
          </a>
        ) : (
          <a
            key={url}
            href={fileHref(url)}
            target="_blank"
            rel="noreferrer"
            className="relative z-10 inline-flex h-7 max-w-[16rem] items-center gap-1.5 rounded-lg border border-line bg-panel px-2.5 text-12 hover:bg-hover"
          >
            <FileText className="size-3.5 flex-none text-mute" />
            <span className="min-w-0 truncate">{name}</span>
          </a>
        )
      })}
    </div>
  )
}

function toWhom(it: Extract<Item, { kind: 'talk' }>) {
  if (it.who === 'chat') return 'closed with this result'
  if (it.who === 'you') return it.answer ? 'answered planner' : 'to planner'
  return it.ask ? 'asked you' : 'to you'
}

const SPEAKER = {
  you: { kind: 'user', name: () => 'you', label: 'You' },
  planner: { kind: 'planner', name: (key: string) => key, label: 'Planner' },
  chat: { kind: 'chat', name: (key: string) => 'chat-' + key, label: 'Research chat' },
} as const

function Talk({ taskKey, it }: { taskKey: string; it: Extract<Item, { kind: 'talk' }> }) {
  const who = SPEAKER[it.who]
  return (
    <RowFrame
      head
      lead={<MemberHead kind={who.kind} name={who.name(taskKey)} />}
      title={
        <span className="flex items-baseline gap-1.5">
          <span>{who.label}</span>
          <span className="text-meta font-normal text-faint">
            {toWhom(it)} · <Age epoch={it.ts} />
          </span>
        </span>
      }
    >
      {it.text && (
        <Fold>
          <Md className="max-w-[60rem] text-body">{it.text}</Md>
        </Fold>
      )}
      {it.ask && it.ask.options.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5 pt-1">
          {it.ask.options.map(o => {
            const chosen = it.ask?.answer_key === o.key
            return (
              <Tag key={o.key} tone={chosen ? 'done' : undefined}>
                {chosen && <Check aria-hidden className="size-3" />}
                {o.label}
              </Tag>
            )
          })}
        </div>
      )}
      <Files taskKey={taskKey} it={it} />
    </RowFrame>
  )
}

function EventRow({ taskKey, it }: { taskKey: string; it: Extract<Item, { kind: 'event' }> }) {
  const a = actorOf(it.who, it.tag, taskKey)
  return (
    <RowFrame
      compact
      head
      lead={
        <span title={a.label} className="flex">
          <MemberHead kind={a.kind} name={a.name} />
        </span>
      }
      title={it.text}
      titleClass="font-normal"
      className={it.fresh ? 'bg-accent/10' : undefined}
    >
      <Meta
        items={[
          <span key="w" className="text-mute">
            {a.label}
          </span>,
          <Tag key="k">{it.tag}</Tag>,
          it.fresh && (
            <Tag key="n" tone="accent" title="Not seen yet">
              new
            </Tag>
          ),
          it.forForeman && (
            <Tag key="h" tone="work" title="The foreman has not been told yet">
              for foreman
            </Tag>
          ),
          <Age key="a" epoch={it.ts} />,
        ]}
      />
    </RowFrame>
  )
}

const cardRows = (taskKey: string, list: Item[]): FeedRow[] =>
  list.map((it, n) => ({
    key: 'c' + n,
    ts: it.ts,
    seq: 0,
    run: runKey(it),
    fresh: it.kind === 'event' && !!it.fresh,
    family: familyOf(tagOf(it)),
    node: it.kind === 'talk' ? <Talk taskKey={taskKey} it={it} /> : <EventRow taskKey={taskKey} it={it} />,
  }))

// What the planner is doing about the notes: running, waiting for an answer, or the notes it has not got yet.
export function callLine(detail: TaskDetail | null, firstRun = false): string {
  if (detail?.call === 'locked') return 'The research chat holds the task'
  if (detail?.call === 'waiting') return 'Planner waits for your answer'
  if (detail?.call === 'running') return 'Planner is running'
  const n = detail?.waiting ?? 0
  if (n <= 0) return ''
  const notes = n === 1 ? '1 note' : `${n} notes`
  if (detail?.call === 'ready') return `Planner starts on ${notes}`
  return firstRun ? `${notes} waiting for the planner's start` : `${notes} waiting for the planner's next start`
}

function placeholderOf(detail: TaskDetail | null, firstRun: boolean) {
  if (detail?.call === 'ready') return 'Planner starts on it'
  return firstRun && !detail?.call ? 'Planner reads it when it starts' : undefined
}

// `bare` leaves the card to the caller, who frames it.
export function Activity({
  t,
  taskKey,
  detail,
  bare,
}: {
  t?: TaskRow
  taskKey: string
  detail: TaskDetail | null
  bare?: boolean
}) {
  const panel = usePanel()
  const firstRun = !!t?.can.start
  const line = callLine(detail, firstRun)
  const locked = chatLock(t, detail)
  const events = useContext(TaskFixture)?.events
  const head = (
    <>
      <div className={clsx('flex items-start gap-2 border-b border-line', panel ? 'px-3 py-2' : 'px-4 py-2.5')}>
        <div className="min-w-0 flex-1">
          <Composer
            bare
            draft={`task:${taskKey}:note`}
            label="Write to planner"
            placeholder={placeholderOf(detail, firstRun)}
            disabled={locked}
            onSend={(text, files) => commentTask(taskKey, text, files)}
          />
        </div>
        {t?.can.seen && (
          <Cmd
            cmd="seen"
            args={seenArgs(t)}
            icon={<Eye className="size-3.5" />}
            label="Seen"
            tone="you"
            title="Mark the MR events seen"
          />
        )}
      </div>
      {line && (
        <div
          className={clsx(
            'border-b border-line py-1.5 text-meta',
            panel ? 'px-3' : 'px-4',
            detail?.call === 'running' ? 'text-work' : 'text-mute',
          )}
        >
          {line}
        </div>
      )}
    </>
  )
  return (
    <div id="t-activity" className={clsx(!panel && !bare && 'card overflow-hidden')}>
      {head}
      <Timeline
        filter={{ task: taskKey }}
        families="activity:family"
        extra={cardRows(taskKey, items(t, detail))}
        hide={e => fromCard(e, detail)}
        fixed={events}
      />
    </div>
  )
}
