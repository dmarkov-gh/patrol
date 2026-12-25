import clsx from 'clsx'
import { Fragment, useCallback, useState, type ReactNode } from 'react'

import { commentIssue, getIssueBanter } from '../../lib/api'
import { feedStamp, toIssueRow, type ItemView } from '../../lib/cards'
import { roleName } from '../../lib/names'
import { roleInfo } from '../../lib/registry'
import { href, useAnchor, usePanel } from '../../lib/route'
import { ToneText } from '../../rows/parts'
import { Banter } from '../../ui/banter'
import { Blocks } from '../../features/bus'
import { Composer } from '../../ui/composer'
import { FileList } from '../../ui/file-list'
import { Fold } from '../../ui/fold'
import { Age } from '../../ui/marks'
import { Empty } from '../../ui/section'
import { Viewer } from '../../ui/viewer'
import { banterOrder, ShowMore, useWindow, type ReadWindow } from '../../ui/windowed-list'
import { byModel, Critter, HEAD_SLOT, MemberHead } from '../../scene/critter'
import { AreaCritter, useAreaOf } from '../areas/areas'
import { TextBlock } from './item-texts'

import type { BanterEntry } from '../../api/web'
import type { Attachment, FeedComment, FeedLine, IssueRow } from '../../lib/types'

const isKey = (who: string) => /^[A-Z][A-Z0-9]*-/.test(who)

// An area's author reads as its name, linking to its page.
export function Name({ who }: { who: string }) {
  const a = useAreaOf(who)
  if (!a) return who === 'user' ? 'You' : roleName(who)
  return (
    <a href={href('team', a.area.agent)} className="hover:underline">
      {a.area.name}
    </a>
  )
}

function Head({ who, what, at, inline }: { who: string; what?: ReactNode; at?: number; inline?: ReactNode }) {
  return (
    <div className="min-h-4 text-12 leading-4">
      {isKey(who) ? (
        <a href={href('task', who)} className="font-mono text-accent">
          {who}
        </a>
      ) : (
        <span className="font-medium">
          <Name who={who} />
        </span>
      )}
      {what && <span className="ml-2 text-label tracking-wide text-mute uppercase">{what}</span>}
      {inline && <span className="ml-2 text-mute">{inline}</span>}
      {at ? <Age epoch={at} className="ml-2 text-time text-faint" /> : null}
    </div>
  )
}

// A compact feed line: who did what, then when.
export function Event({ e, panel }: { e: FeedLine; panel?: boolean }) {
  const text = e.text && (e.tone ? <ToneText tone={e.tone}>{e.text}</ToneText> : e.text)
  return (
    <Item slot={<Who who={e.who} head />} panel={panel}>
      <div className="min-h-5 min-w-0 flex-1 text-12 leading-5 break-words">
        <span className="font-medium">
          <Name who={e.who} />
        </span>{' '}
        <span className="text-mute">{e.what}</span> {text}
        {e.note && <span className="ml-1 text-time text-faint">({e.note})</span>}
        <Age epoch={e.ts} className="ml-2 text-time text-faint" />
      </div>
    </Item>
  )
}

function Item({
  slot,
  inset,
  wide,
  panel,
  id,
  children,
}: {
  slot: ReactNode
  inset?: boolean
  wide?: boolean
  panel?: boolean
  id?: string
  children: ReactNode
}) {
  return (
    <li
      id={id}
      className={clsx(
        'flex items-start rounded-md transition-colors data-[flash]:bg-accent/10 motion-reduce:transition-none',
        panel ? 'gap-2' : 'gap-x-3',
        wide && 'max-w-[60rem]',
      )}
    >
      <span style={HEAD_SLOT} className={clsx('flex flex-none items-center justify-center', inset && 'mt-2.5')}>
        {slot}
      </span>
      {children}
    </li>
  )
}

// A member's mark: its head at the one message size, or with `head` off its whole body.
export function Who({ who, model, head = false }: { who: string; model?: string; head?: boolean }) {
  const k = roleInfo(who)?.critter
  const a = useAreaOf(who)
  const draw = (kind: string, name: string) =>
    head ? <MemberHead kind={kind} name={name} /> : <Critter kind={kind} name={name} mood="idle" />
  if (a) return <AreaCritter area={a.area} busy={false} head={head} />
  if (who === 'user') return draw('user', 'you')
  if (who === 'patrol') return draw('patrol', 'patrol')
  const task = who.startsWith('task:') ? who.slice(5) : who
  if (isKey(task)) return draw('planner', task)
  if (who.startsWith('review:')) return draw('reviewer', who)
  if (!k) return <span className="size-2 rounded-full bg-mute" />
  return draw(k, byModel(k) ? model || 'sonnet' : who)
}

export type Files = Attachment[]

// The routed viewer link of a file in an item's feed, given where its comment's files start in the viewer set.
export const routed = (id: number, start?: number) =>
  start === undefined ? undefined : (k: number) => href('issues', 'issue', String(id), 'view', String(start + k + 1))

// A split part's filed message is the steward's rewrite; the user's own words stay in the parent.
const authorOf = (c: FeedComment) => (c.kind === 'filed' && c.meta?.split_from ? 'steward' : c.who)

// The label of a patrol-written comment's kind; the ids it names come from the comment's meta.
const KIND_LABELS: Record<string, (c: FeedComment) => string> = {
  rewrote: () => 'rewrote the card',
  holds: () => 'card holds',
  split: c => `split into ${(c.meta?.into ?? []).map(n => '#' + n).join(' and ')}`.trim(),
  merged: c => `merged from #${c.meta?.from}`,
  dep: c => `added dep #${c.meta?.dep}`,
  unstuck: () => 'no longer stuck',
  'left-as-is': () => 'left as is',
  rerun: () => 'note for the rerun',
}

const kindLabel = (c: FeedComment) => KIND_LABELS[c.kind]?.(c) ?? c.kind

export function CommentView({
  i,
  c,
  local,
  start,
  onView,
  panel,
}: {
  i: IssueRow
  c: FeedComment
  local?: Files
  start?: number
  panel?: boolean
  onView: (items: Files, n: number) => void
}) {
  const filed = c.kind === 'filed'
  const who = authorOf(c)
  const items = local ?? c.files ?? []
  const lead =
    (c.meta?.split_from && `split from #${c.meta.split_from}`) ||
    (c.meta?.filed_by && `filed by the ${c.meta.filed_step} of #${c.meta.filed_by}`)
  const text = lead ? `${lead}${c.text && '\n\n'}${c.text}` : c.text
  const label = kindLabel(c)
  const what = c.kind !== 'comment' && (c.tone ? <ToneText tone={c.tone}>{label}</ToneText> : label)
  const routedAt = local ? undefined : start
  const phone = c.meta?.from_phone && 'from the phone'
  const body = (
    <>
      {text && (
        <Fold>
          <Blocks
            blocks={lead ? undefined : c.blocks}
            fallback={text}
            issueLinks
            time={false}
            className="max-w-[60rem] text-body leading-relaxed break-words"
          />
        </Fold>
      )}
      <FileList items={items} link={routed(i.id, routedAt)} onView={onView} />
    </>
  )
  if (filed)
    return (
      <TextBlock
        kind="filed"
        slot={<Who who={who} model={c.model} head />}
        who={<Name who={who} />}
        label="Filed"
        meta={phone}
        at={i.at}
        panel={panel}
      >
        {body}
      </TextBlock>
    )
  return (
    <Item slot={<Who who={who} model={c.model} head />} panel={panel} id={c.anchor}>
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <Head who={who} what={what} at={c.ts} inline={phone} />
        {body}
      </div>
    </Item>
  )
}

// A text of the item drawn among its banter at `ts`; `anchor` is the id of its block.
export type TextRow = { ts: number; node: ReactNode; anchor?: string }

const STEP_ANCHOR = /^step-(\d+)$/
const IDLE: ReadWindow = () => Promise.resolve({ entries: [], total: 0, window: 0 })

// The newest window of an item's banter, read from `read` (the banter route when absent); a link to a step reads pages
// down to it, one to a text down to an entry at or older than that text.
export function useItemBanter(item: ItemView | undefined, texts: TextRow[], read?: ReadWindow) {
  const anchor = useAnchor()
  const id = item?.id ?? 0
  const readRoute = useCallback<ReadWindow>((before, signal) => getIssueBanter(id, before, signal), [id])
  const step = STEP_ANCHOR.exec(anchor)
  const at = texts.find(t => t.anchor === anchor)?.ts
  let want: ((e: BanterEntry) => boolean) | undefined
  if (step) want = e => e.kind === 'step' && e.id === Number(step[1])
  else if (at !== undefined) want = e => e.ts <= at
  return useWindow({
    scope: 'item:' + id,
    stamp: feedStamp(item),
    read: item ? (read ?? readRoute) : IDLE,
    order: banterOrder,
    want,
  })
}

// The Banter section of a part or review: the box to `to` on top when given, then the window of the item's comments,
// answers and events with the `texts` rows among them, the newest first, with their files. `bare` leaves the section to
// the caller.
export function ItemTalk({
  item,
  id,
  to,
  pending,
  texts = [],
  win,
  bare,
}: {
  item: ItemView
  id: string
  to?: string
  pending?: boolean
  texts?: TextRow[]
  win: ReturnType<typeof useItemBanter>
  bare?: boolean
}) {
  const panel = usePanel()
  const [view, setView] = useState<{ items: Attachment[]; n: number } | null>(null)
  const row = toIssueRow(item)
  const from = win.hidden > 0 ? (win.entries.at(-1)?.ts ?? 0) : 0
  const mine = texts.filter(t => t.ts >= from)
  const rows: TextRow[] = [
    ...win.entries.flatMap(e => {
      if (e.line) return [{ ts: e.ts, node: <Event key={e.key} e={e.line} panel={panel} /> }]
      if (!e.row) return []
      const node = (
        <CommentView key={e.key} i={row} c={e.row} panel={panel} onView={(items, n) => setView({ items, n })} />
      )
      return [{ ts: e.ts, node }]
    }),
    ...mine.map((t, n) => ({ ts: t.ts, node: <Fragment key={'t' + n}>{t.node}</Fragment> })),
  ].sort((p, q) => q.ts - p.ts)
  let loading: string | undefined
  if (pending) loading = 'Loading the comments'
  else if (!win.ready) loading = 'Loading the banter'
  const count = win.total + mine.length
  const more = <ShowMore hidden={win.hidden} busy={win.busy} onShow={win.more} />
  const error = win.err && `Banter did not load: ${win.err}`
  const composer = to && (
    <Composer
      tight={bare}
      draft={`part:${item.id}:comment`}
      label={'Write to ' + to}
      onSend={(text, files) => commentIssue(item.id, text, files)}
    />
  )
  const nodes = !loading && rows.map(r => r.node)
  const empty = 'Nothing said yet.'
  return (
    <>
      {bare ? (
        <>
          {composer}
          {loading && (
            <div className="px-3 py-2.5">
              <div className="shimmer h-4 w-2/3 rounded" role="status" aria-label={loading} />
            </div>
          )}
          {error && <p className="px-3 py-2.5 text-body text-fail">{error}</p>}
          <ol className="flex flex-col gap-4 px-3 py-2.5 empty:hidden">{nodes}</ol>
          {more}
          {!count && !loading && <Empty compact>{empty}</Empty>}
        </>
      ) : (
        <Banter id={id} count={count} more={more} error={error} composer={composer} loading={loading} empty={empty}>
          {nodes}
        </Banter>
      )}
      {view && (
        <Viewer items={view.items} n={view.n} onClose={() => setView(null)} onStep={n => setView({ ...view, n })} />
      )}
    </>
  )
}
