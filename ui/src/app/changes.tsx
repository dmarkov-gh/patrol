import * as DM from '@radix-ui/react-dropdown-menu'
import clsx from 'clsx'
import { CircleArrowUp, Hand as HandIcon, Loader2, PenLine, Tag as TagIcon } from 'lucide-react'
import { Fragment, useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from 'react'

import { fixtureState } from '../fixtures/fixture'
import { typingIn } from './hooks'
import { phoneWhy } from '../lib/api'
import { checksOf } from '../lib/board'
import { fullPhone } from '../lib/entry'
import { BOARD_ID } from '../pages/leader/leader'
import { Bullets, ChangedNote, first, stateLabel, stateTone } from '../pages/steward/shared'
import { goHash, href, useNarrow, usePanel } from '../lib/route'
import { keepKeys, MergeTagBody } from '../rows/merge-tag'
import { Meta, Stamp, ToneText } from '../rows/parts'
import { startUpdate, usePersistent, useRestart } from '../lib/store'
import { noteUpdate } from '../lib/update-trail'
import { OpenBtn, useAction } from '../ui/cmd'
import { FOCUSABLE, useDeskKeys } from '../ui/desk-keys'
import { Age, Dot, Kbd } from '../ui/marks'
import { BottomFade, TopFade, useEdges } from '../ui/scroll-fade'
import { WALK_MOVE } from './walk'
import { moveCount, moveGroups, OPEN_MOVES, YourMoveList } from './your-move'

import type { Board, IssueRow, Tone } from '../lib/types'

const HEAD =
  'flex h-9 items-center gap-1.5 px-3 text-label font-semibold uppercase tracking-wide text-mute phone:h-auto phone:min-h-9 phone:py-1'
const ROW =
  'flex items-start gap-2 border-t border-line px-3 py-2 text-12h outline-none cursor-pointer first:border-t-0 data-[highlighted]:bg-hover'
const EARLIER = 6

type Ahead = NonNullable<Board['ahead']>[number]

const at = (i: IssueRow) => i.closed_at ?? i.flow?.updated ?? 0
const listed = (i: IssueRow) => i.state === 'done' || (i.state === 'landed' && checksOf(i).length > 0)

function Update() {
  const phase = useRestart()
  const why = phoneWhy('reload')
  return (
    <DM.Item
      data-update
      disabled={!!phase || !!why}
      title={why}
      onSelect={e => {
        e.preventDefault()
        startUpdate()
      }}
      className={clsx(
        'ml-auto inline-flex h-7 items-center gap-1.5 rounded-lg px-2.5 text-12 font-medium tracking-normal normal-case outline-none',
        why
          ? 'cursor-not-allowed border border-line text-mute'
          : 't-you chip-t cursor-pointer hover:brightness-110 data-[disabled]:cursor-progress data-[disabled]:hover:brightness-100 data-[highlighted]:ring-2 data-[highlighted]:ring-[var(--t)]',
      )}
    >
      {phase ? <Loader2 className="size-3.5 animate-spin" /> : <CircleArrowUp className="size-3.5" />}
      Update
      {why && <span className="sr-only"> ({why})</span>}
    </DM.Item>
  )
}

export function Hold({ issue }: { issue?: number }) {
  const text = `Reload after ${issue ? `#${issue}` : 'a land'}: new work waits for it`
  if (!issue) return <div className="px-3 py-2 text-12h text-mute">{text}</div>
  return (
    <button
      type="button"
      onClick={() => goHash(href('issues', 'issue', String(issue)))}
      data-leaves={href('issues', 'issue', String(issue))}
      className="block w-full cursor-pointer px-3 py-2 text-left text-12h text-mute outline-none hover:text-fg"
    >
      {text}
    </button>
  )
}

function Change({ i }: { i: IssueRow }) {
  const open = i.state === 'landed' ? checksOf(i).length : 0
  return (
    <DM.Item
      className={ROW}
      data-leaves={href('issues', 'issue', String(i.id))}
      onSelect={() => goHash(href('issues', 'issue', String(i.id)))}
    >
      <span className="mt-1 flex size-4 flex-none items-center justify-center">
        <Dot tone={stateTone(i)} title={stateLabel(i)} />
      </span>
      <div className="min-w-0 flex-1">
        <span className="line-clamp-2 font-medium break-words">
          <span className="font-mono font-normal text-accent">#{i.id}</span> {first(i.text)}
        </span>
        <Meta
          items={[
            <Fragment key="r">
              <ToneText tone={stateTone(i)}>{stateLabel(i)}</ToneText>
              {at(i) ? (
                <>
                  {' '}
                  <Stamp>
                    <Age epoch={at(i)} />
                  </Stamp>
                </>
              ) : null}
            </Fragment>,
            open > 0 && <span key="c">checks pending{open > 1 ? ` ${open}` : ''}</span>,
            i.note && (
              <span key="s" className="font-mono">
                {i.note.slice(0, 7)}
              </span>
            ),
            i.category,
          ]}
        />
        {i.changed_note ? (
          <ChangedNote i={i} className="mt-1" />
        ) : (
          i.result_plain && <Bullets text={i.result_plain} className="mt-1" />
        )}
      </div>
    </DM.Item>
  )
}

function Commit({ c }: { c: Ahead }) {
  return (
    <div className="flex items-start gap-2 border-t border-line px-3 py-2 text-12h first:border-t-0">
      <span className="mt-1 flex size-4 flex-none items-center justify-center">
        <Dot tone="done" title="Available" />
      </span>
      <span className="line-clamp-2 min-w-0 flex-1 font-medium break-words">
        <span className="font-mono font-normal text-mute">{c.sha.slice(0, 7)}</span> {c.subject}
      </span>
    </div>
  )
}

type Release = NonNullable<Board['patrol_release']>
type Run = NonNullable<Release['run']>

const RELEASE_BTN =
  'inline-flex h-7 flex-none cursor-pointer items-center gap-1.5 rounded-lg border border-line px-2.5 text-12 font-medium tracking-normal normal-case outline-none hover:bg-hover aria-disabled:cursor-not-allowed aria-disabled:text-mute aria-disabled:hover:bg-transparent'

// The run's state word and tone, then the meta items after it.
function runState(r: Release, run?: Run): [string, Tone, string[]] {
  if (!run) return [r.tag ? `since ${r.tag}` : 'no release tag yet', 'idle', []]
  switch (run.state) {
    case 'started':
      return ['pushing', 'work', [run.tag]]
    case 'refused':
      return ['stopped', 'fail', [`${run.tag} not pushed`]]
    case 'failed':
      return ['push failed', 'fail', [run.tag]]
  }
  const check = run.check || 'pending'
  return [`check ${check}`, CHECK_TONE[check] ?? 'work', [`${run.tag} pushed`]]
}

const CHECK_TONE: Record<string, Tone> = { passed: 'done', failed: 'fail' }

// Why Release takes no tap, '' when it does.
function inert(r: Release, retry: string, pushing: boolean): string {
  if (!r.tag) return 'No vX.Y.Z tag to release after'
  if (!retry && r.count === 0) return 'Nothing new since ' + r.tag
  return pushing ? 'A release is running' : ''
}

type ReleaseText = NonNullable<Release['text']>

const WRITING = 'Editor is writing the text'

// The release text of the preview's ?state=release-writing and release-failed.
const FIXTURE_TEXT: Record<string, Pick<ReleaseText, 'state' | 'why'> | undefined> = {
  'release-writing': { state: 'started' },
  'release-failed': { state: 'failed', why: 'editor wrote no release text: timeout' },
}

function shownText(text?: ReleaseText): ReleaseText | undefined {
  const over = FIXTURE_TEXT[fixtureState() ?? '']
  return over ? { at: 0, ...text, ...over } : text
}

function writeLabel(text?: ReleaseText): string {
  if (text?.state === 'failed') return 'Retry'
  return text?.id ? 'Write again' : 'Write with editor'
}

// The release block at the foot of Updates: commits since the last tag, the last run and Release, or Retry after a
// failed push with its tag.
function ReleaseBlock({ r }: { r: Release }) {
  const run = r.run
  const retry = run?.state === 'failed' ? run.tag : ''
  const [open, setOpen] = useState(false)
  const [value, setValue] = useState(r.patch ?? '')
  const [at, setAt] = useState({ next: r.patch ?? '', minor: r.minor ?? '' })
  const tag = retry || value.trim()
  const text = shownText(r.text)
  const textId = text?.id ?? 0
  // The user's edit holds for the text it was made on; a newer text replaces it.
  const [edit, setEdit] = useState<{ id: number; value: string }>()
  const notes = edit?.id === textId ? edit.value : (text?.text ?? (r.subjects ?? []).join('\n'))
  const write = useAction('patrol-release-text')
  const writing = text?.state === 'started' || write.busy
  const a = useAction('patrol-release', retry ? { version: tag } : { version: tag, notes })
  const page = useAction('patrol-release', { version: run?.tag ?? '' })
  const pushing = run?.state === 'started' || a.busy
  const why = inert(r, retry, pushing)
  const [word, tone, items] = runState(r, run)
  const press = () => {
    if (why) return
    if (retry) return void a.fire()
    setAt({ next: r.patch ?? '', minor: r.minor ?? '' })
    setValue(r.patch ?? '')
    setEdit(undefined)
    setOpen(true)
  }
  return (
    <div className="relative flex-none border-t border-line px-3 pb-2">
      <div className="flex min-h-10 flex-wrap items-center gap-1.5 py-1 text-label font-semibold tracking-wide text-mute uppercase">
        Release <span className="font-normal text-faint tabular-nums">{r.count}</span>
        <button
          type="button"
          aria-disabled={!!why || undefined}
          title={why || undefined}
          onClick={press}
          className={clsx(RELEASE_BTN, 'ml-auto', pushing && 'cursor-progress')}
        >
          {pushing ? <Loader2 className="size-3.5 animate-spin" /> : <TagIcon className="size-3.5" />}
          {retry ? 'Retry ' + retry : 'Release'}
        </button>
        {run?.url && <OpenBtn href={run.url} title="GitHub check" />}
        {run?.page && (
          <a
            href={run.page}
            target="_blank"
            rel="noopener noreferrer"
            className="flex-none text-12 font-medium tracking-normal text-accent normal-case hover:underline"
          >
            GitHub Release
          </a>
        )}
      </div>
      <Meta
        items={[
          <ToneText key="s" tone={tone}>
            {word}
          </ToneText>,
          ...items,
          run && (
            <Stamp key="a">
              <Age epoch={run.at} />
            </Stamp>
          ),
        ]}
      />
      {run?.why && (run.state === 'failed' || run.state === 'refused') && (
        <div className="mt-0.5 font-mono text-meta break-words text-mute">{run.why}</div>
      )}
      {run?.page_why && <div className="mt-0.5 font-mono text-meta break-words text-mute">{run.page_why}</div>}
      {run?.page_retry && (
        <button
          type="button"
          onClick={() => void page.fire()}
          aria-disabled={page.busy || undefined}
          className={clsx(RELEASE_BTN, 'mt-1', page.busy && 'cursor-progress')}
        >
          {page.busy && <Loader2 className="size-3.5 animate-spin" />}
          Retry GitHub Release
        </button>
      )}
      {open && (
        <div
          role="dialog"
          aria-label="Release"
          className="absolute right-2 bottom-full z-10 mb-2 w-[min(22rem,calc(100%-1rem))] rounded-xl border border-line bg-panel p-3 shadow-2xl shadow-black/20"
        >
          <MergeTagBody
            next={at.next}
            minor={at.minor}
            proposed={r.patch}
            value={value}
            onValue={setValue}
            verb="Release"
            busy={writing}
            note={writing ? WRITING : 'Pushes one signed commit and the tag to origin.'}
            onCancel={() => setOpen(false)}
            onConfirm={() => {
              setOpen(false)
              void a.fire()
            }}
          >
            <div className="mt-2 flex items-center pb-1 text-meta text-faint">
              Description
              <button
                type="button"
                aria-disabled={writing || undefined}
                title={writing ? WRITING : undefined}
                onClick={() => {
                  if (!writing) void write.fire()
                }}
                className={clsx(RELEASE_BTN, 'ml-auto text-fg', writing && 'cursor-progress')}
              >
                {writing ? <Loader2 className="size-3.5 animate-spin" /> : <PenLine className="size-3.5" />}
                {writeLabel(text)}
              </button>
            </div>
            <textarea
              aria-label="Description"
              value={notes}
              rows={10}
              readOnly={writing}
              onChange={e => setEdit({ id: textId, value: e.target.value })}
              onKeyDown={keepKeys}
              className="block w-full min-w-0 rounded-lg border border-line bg-bg px-2 py-1 text-12 outline-none focus:border-accent/60"
            />
            {!writing && text?.state === 'failed' && (
              <div className="mt-1 text-meta break-words">
                <ToneText tone="fail">{text.why}</ToneText>
              </div>
            )}
            {!writing && !!text?.behind && (
              <div className="mt-1 text-meta text-mute">
                {text.behind === 1 ? '1 newer commit is' : `${text.behind} newer commits are`} not in the text
              </div>
            )}
          </MergeTagBody>
        </div>
      )}
    </div>
  )
}

const MENU = 'z-50 flex flex-col overflow-hidden border-line bg-panel data-[state=open]:animate-[pop_.12s_ease-out]'
const BODY = 'min-h-0 flex-1 scroll-py-8 [scrollbar-width:none] overflow-auto [&::-webkit-scrollbar]:hidden'
const HALF =
  'flex h-6 flex-none cursor-pointer items-center justify-center gap-1 rounded-[4px] px-1.5 text-time leading-none font-semibold tabular-nums first:rounded-l-full last:rounded-r-full'
const RING = 'ring-2 ring-[var(--t)]'
const TAB =
  'flex h-9 flex-1 cursor-pointer items-center justify-center gap-1.5 border-b-2 text-12 font-semibold outline-none hover:bg-hover focus-visible:bg-hover'

type Tab = 'move' | 'updates'

function Tabs({ tab, move, news, onTab }: { tab: Tab; move: number; news: number; onTab: (t: Tab) => void }) {
  const items: [Tab, string, number][] = [
    ['move', 'Your move', move],
    ['updates', 'Updates', news],
  ]
  return (
    <div role="tablist" className="flex flex-none border-b border-line">
      {items.map(([id, label, n]) => (
        <button
          key={id}
          type="button"
          role="tab"
          aria-selected={tab === id}
          onClick={() => onTab(id)}
          className={clsx(TAB, tab === id ? 'border-accent text-fg' : 'border-transparent text-mute hover:text-fg')}
        >
          {label}
          {n > 0 && <span className="font-normal text-faint">{n}</span>}
        </button>
      ))}
    </div>
  )
}

// Ends a tab's body: focuses the row of the walk's `stop`, else, when `take` says a key brought the user here, its
// first row, else the tab. Update is no row, as Enter on it reloads at once.
function Aim({ take, stop }: { take: () => boolean; stop?: string }) {
  const at = useRef<HTMLSpanElement>(null)
  const aim = useEffectEvent(() => {
    const body = at.current?.parentElement
    if (!body || !(take() || stop)) return
    const row = body.querySelector<HTMLElement>(stop ? `[data-stop="${stop}"]` : '[role=menuitem]:not([data-update])')
    const tab = body.closest('[role=menu]')?.querySelector<HTMLElement>('[role=tab][aria-selected=true]')
    ;(row ?? tab)?.focus({ preventScroll: true })
    if (stop) row?.scrollIntoView?.({ block: 'nearest' })
  })
  // Runs before the menu's own entry focus, which then leaves the focus where it is.
  useEffect(() => aim(), [stop])
  return <span ref={at} hidden />
}

const TAB_KEYS: Record<string, Tab | undefined> = {
  ArrowLeft: 'move',
  ArrowRight: 'updates',
  KeyM: 'move',
  KeyU: 'updates',
}

export const COLUMN_ID = 'column'

const EDGE = 8

type Held = { el: Element | null; page?: HTMLElement | null; top: number; hash: string }

type Sheet = { side: number; shift: number; width: number; height: number }

// The sheet runs from the header to the column's far edge, upward on a paired phone, else down: across the column's
// full width in Lookout, in Bridge at most 60rem wide against the header row's right edge and EDGE short of the column's
// left one. The walk's own menu ends at the walk bar, which steps on.
function measure(anchor: HTMLElement | null, bridge: boolean, walked: boolean): Sheet | null {
  const column = document.getElementById(COLUMN_ID)
  const header = anchor?.closest('header')
  if (!anchor || !column || !header) return null
  const p = anchor.getBoundingClientRect()
  const c = column.getBoundingClientRect()
  const h = header.getBoundingClientRect()
  const up = fullPhone()
  const bar = walked ? column.querySelector('[data-walk-bar]')?.getBoundingClientRect() : undefined
  // Where the sheet ends: upward from the header or its bar, else down to the column's end or the bar.
  const from = bar?.top ?? h.top
  const side = up ? p.top - from : h.bottom - p.bottom
  const height = up ? from - c.top : (bar?.top ?? c.bottom) - h.bottom
  const row = header.firstElementChild
  if (!bridge || !(row instanceof HTMLElement)) return { side, shift: c.left - p.left, width: c.width, height }
  const rem = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16
  const right = row.getBoundingClientRect().right - (parseFloat(getComputedStyle(row).paddingRight) || 0)
  const width = Math.min(c.width, 60 * rem, right - c.left - EDGE)
  return { side, shift: right - width - p.left, width, height }
}

// One pill of two halves and one menu: ✋ opens Your move, ↑ and behind-main open Updates. Behind main the count is
// what the running build lacks, else what is new since the menu was last opened. `caps` draws the keys m and u in the
// halves, `keys` makes them work: m opens Your move with nothing in it too.
export const Changes = ({ b, ...rest }: { b: Board | null; caps?: boolean; keys?: boolean }) =>
  b && <Pill b={b} {...rest} />

function Pill({ b, caps, keys }: { b: Board; caps?: boolean; keys?: boolean }) {
  const { ref, top, bottom } = useEdges()
  const [seen, setSeen] = usePersistent('changes-seen', 0)
  const [open, setOpen] = useState(false)
  const [tab, setTab] = useState<Tab>('move')
  const [base, setBase] = useState(0)
  const pill = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  const phone = fullPhone()
  const narrow = !!useNarrow()
  const bridge = !usePanel()
  const [sheet, setSheet] = useState<Sheet | null>(null)
  const shown = open && !narrow
  const restart = useRestart()
  // The row the walk stands on in Your move.
  const [walked, setWalked] = useState<string>()
  const walking = walked !== undefined
  useLayoutEffect(() => {
    if (!shown) return
    const fit = () => {
      noteUpdate('Changes.fit')
      setSheet(measure(trigger.current, bridge, walking))
    }
    const onScroll = (e: Event) => {
      if (e.target instanceof Node && e.target.contains(trigger.current)) fit()
    }
    fit()
    window.addEventListener('resize', fit)
    document.addEventListener('scroll', onScroll, true)
    return () => {
      window.removeEventListener('resize', fit)
      document.removeEventListener('scroll', onScroll, true)
    }
  }, [shown, bridge, walking])
  const built = b.built_at ?? 0
  const behind = !!b.stale
  const moves = moveCount(moveGroups(b))
  const newest = (x: IssueRow, y: IssueRow) => at(y) - at(x) || y.id - x.id
  const done = b.steward.issues.filter(listed).sort(newest)
  const cut = open ? base : seen || built
  const pending = new Set(b.steward.pending ?? [])
  const fresh = behind ? b.steward.issues.filter(i => pending.has(i.id)).sort(newest) : done.filter(i => at(i) > cut)
  const older = behind ? done.filter(i => !pending.has(i.id)) : done.filter(i => at(i) <= cut)
  const rest = older.slice(0, EARLIER)
  const lead = behind ? 'Available' : 'New'
  const groups: [string, IssueRow[]][] = [
    [lead, fresh],
    ['Installed', rest],
  ]
  const commits = behind ? (b.ahead ?? []) : []
  const n = fresh.length + commits.length
  const what = behind || n ? lead : 'Installed'
  const found = n ? `${what}: ${n}` : what
  const title = restart ? 'patrol restarting: ' + restart : found

  const show = (t: Tab) => {
    setTab(t)
    if (t === 'updates' && done.length) setSeen(at(done[0]))
  }
  const openOn = (t: Tab) => {
    if (!open) setBase(seen || built)
    setOpen(true)
    show(t)
  }
  const openMoves = useEffectEvent(() => openOn('move'))
  useEffect(() => {
    const listen = () => openMoves()
    addEventListener(OPEN_MOVES, listen)
    return () => removeEventListener(OPEN_MOVES, listen)
  }, [])
  const toggleOn = (t: Tab) => {
    if (!open) openOn(t)
    else if (tab === t) setOpen(false)
    else show(t)
  }
  const close = () => {
    setWalked(undefined)
    setOpen(false)
  }
  // Heard in the capture phase: a row's body stops the click on its way up.
  const onFollow = (e: React.MouseEvent<HTMLDivElement>) => {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.shiftKey) return
    const link = e.target instanceof Element && e.target.closest('a[href^="#"]')
    if (link && e.currentTarget.contains(link)) close()
  }
  const ringed = (t: Tab) => open && tab === t
  // Set while the next body drawn takes the focus.
  const aimed = useRef(false)
  const takeAim = () => {
    const was = aimed.current
    aimed.current = false
    return was
  }
  const onMenuKey = (e: React.KeyboardEvent<HTMLDivElement>) => {
    const el = e.target
    if (!(el instanceof HTMLElement)) return
    if (e.metaKey || e.ctrlKey || e.altKey || typingIn(el) || el.closest('[role=dialog]')) return
    if (el.role === 'tab' && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      const rows = e.currentTarget.querySelectorAll<HTMLElement>('[role=menuitem]:not([data-disabled])')
      e.preventDefault()
      rows[e.key === 'ArrowDown' ? 0 : rows.length - 1]?.focus()
      return
    }
    const arrow = e.key === 'ArrowLeft' || e.key === 'ArrowRight'
    // m and u only where `keys` makes them work.
    const to = TAB_KEYS[arrow ? e.key : e.code]
    if (!to || !(arrow || keys)) return
    // Keeps the menu's typeahead off the key.
    e.preventDefault()
    if (e.repeat || to === tab) return
    aimed.current = true
    show(to)
  }
  // What a key took the focus and the page's scroll from, to hand them back.
  const held = useRef<Held | null>(null)
  const byKey = (t: Tab) => {
    const header = trigger.current?.closest('header')
    const page = header?.closest('main')
    held.current = { el: document.activeElement, page, top: page?.scrollTop ?? 0, hash: location.hash }
    header?.scrollIntoView?.({ block: 'nearest' })
    aimed.current = true
    openOn(t)
  }
  const onWalk = useEffectEvent((key?: string) => {
    if (key === undefined) {
      if (walked !== undefined) setOpen(false)
    } else if (!narrow) {
      if (open) show('move')
      else byKey('move')
    }
    setWalked(key)
  })
  useEffect(() => {
    const heard = (e: Event) => {
      if (e instanceof CustomEvent) onWalk(typeof e.detail === 'string' ? e.detail : undefined)
    }
    addEventListener(WALK_MOVE, heard)
    return () => removeEventListener(WALK_MOVE, heard)
  }, [])
  useDeskKeys(
    [
      { code: 'KeyM', away: true, once: true, run: () => byKey('move') },
      { code: 'KeyU', away: true, once: true, run: () => byKey('updates') },
    ],
    !!keys && !narrow,
    true,
  )
  const cap = (key: string) =>
    caps && (
      <span aria-hidden className="inline-flex font-normal">
        <Kbd>{key}</Kbd>
      </span>
    )

  return (
    <div ref={pill} className="mr-2 flex flex-none items-center gap-px self-center phone:mr-0.5">
      <DM.Root
        modal={false}
        open={open && !narrow}
        onOpenChange={o => {
          if (!o) return close()
          // Only a key on the trigger gets here: its pointer press is prevented.
          aimed.current = true
          openOn('updates')
        }}
      >
        {moves > 0 && (
          <button
            type="button"
            title="Your move"
            aria-label={'Your move: ' + moves}
            aria-haspopup="menu"
            aria-expanded={ringed('move')}
            onClick={e => {
              // A click a key made has no detail.
              aimed.current = !e.detail && !ringed('move')
              toggleOn('move')
            }}
            className={clsx(HALF, 't-you chip-t', ringed('move') && RING)}
          >
            {cap('m')}
            <HandIcon className="size-4" />
            {moves}
          </button>
        )}
        <DM.Trigger asChild>
          <button
            ref={trigger}
            type="button"
            title={title}
            aria-label={title}
            aria-expanded={ringed('updates')}
            onPointerDown={e => e.preventDefault()}
            onClick={() => toggleOn('updates')}
            className={clsx(
              HALF,
              ringed('updates') && RING,
              behind && 't-you chip-t',
              !behind && n > 0 && 't-done chip-t',
              !behind && !n && 't-idle bg-hover text-mute hover:text-fg',
            )}
          >
            {cap('u')}
            {restart ? <Loader2 className="size-3.5 animate-spin" /> : <>↑{n > 0 && n}</>}
          </button>
        </DM.Trigger>
        <DM.Portal>
          <DM.Content
            side={phone ? 'top' : 'bottom'}
            align="start"
            sideOffset={sheet?.side ?? 0}
            alignOffset={sheet?.shift ?? 0}
            avoidCollisions={false}
            style={sheet ? { width: sheet.width, height: sheet.height } : undefined}
            className={clsx(MENU, phone ? 'border-t pt-[var(--safe-top)]' : 'border-b')}
            data-walk-menu={walked === undefined ? undefined : ''}
            onClickCapture={onFollow}
            onKeyDown={onMenuKey}
            onKeyDownCapture={e => {
              // A held Enter or Space presses nothing, the row an opening key focused included.
              const field = e.target instanceof Element && typingIn(e.target)
              if (e.repeat && (e.key === 'Enter' || e.key === ' ') && !field) e.preventDefault()
            }}
            onCloseAutoFocus={e => {
              const was = held.current
              held.current = null
              if (!was) return
              e.preventDefault()
              if (document.activeElement && document.activeElement !== document.body) return
              if (was.el instanceof HTMLElement) was.el.focus({ preventScroll: true })
              if (was.page && was.hash === location.hash) was.page.scrollTop = was.top
            }}
            onInteractOutside={e => {
              if (!(e.target instanceof Element)) return
              if (pill.current?.contains(e.target)) e.preventDefault()
              else if (held.current && e.target.closest(FOCUSABLE)) held.current.page = undefined
            }}
          >
            <Tabs tab={tab} move={moves} news={n} onTab={show} />
            <div key={tab} ref={ref} className={BODY}>
              <TopFade show={top} />
              {tab === 'move' ? (
                <div className="p-1.5">
                  {moves ? (
                    <YourMoveList b={b} />
                  ) : (
                    <div className="px-2.5 py-3 text-12h text-mute">Nothing waits for you.</div>
                  )}
                </div>
              ) : (
                <>
                  {b.reload?.critical && <Hold issue={b.reload.issue} />}
                  {!behind && done.length === 0 && <div className="px-3 py-4 text-12h text-mute">No changes yet.</div>}
                  {groups.map(([label, rows], k) =>
                    rows.length || (behind && k === 0) ? (
                      <Fragment key={label}>
                        <div className={clsx(HEAD, k > 0 && 'border-t border-line')}>
                          <DM.Label>
                            {label}{' '}
                            <span className="font-normal text-faint">
                              {rows.length + (k === 0 ? commits.length : 0)}
                            </span>
                          </DM.Label>
                          {behind && k === 0 && <Update />}
                        </div>
                        {rows.map(i => (
                          <Change key={i.id} i={i} />
                        ))}
                        {k === 0 && commits.map(c => <Commit key={c.sha} c={c} />)}
                        {behind && k === 0 && n === 0 && (
                          <div className="px-3 py-2 text-12h text-mute">
                            main has changes under app/, ui/ or cmux/ this build lacks
                          </div>
                        )}
                      </Fragment>
                    ) : null,
                  )}
                  {older.length > EARLIER && (
                    <DM.Item
                      className={clsx(ROW, 'text-accent')}
                      data-leaves={href('issues', 'board')}
                      onSelect={() => goHash(href('issues', 'board') + '#' + BOARD_ID.issues + '-closed')}
                    >
                      Show all
                    </DM.Item>
                  )}
                </>
              )}
              <BottomFade show={bottom} />
              <Aim take={takeAim} stop={tab === 'move' ? walked : undefined} />
            </div>
            {tab === 'updates' && b.patrol_release && <ReleaseBlock r={b.patrol_release} />}
          </DM.Content>
        </DM.Portal>
      </DM.Root>
    </div>
  )
}
