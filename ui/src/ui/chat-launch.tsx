import type { KeyboardEvent, ReactNode, RefObject } from 'react'

import * as DM from '@radix-ui/react-dropdown-menu'
import clsx from 'clsx'
import { Check, ChevronDown, Loader2 } from 'lucide-react'
import { useEffect, useRef, useState, useSyncExternalStore } from 'react'

import { composing } from '../app/hooks'
import { startChat } from '../lib/api'
import { usePanel } from '../lib/route'
import { useAvailable, usePersistent, watchBoard, type StartScope } from '../lib/store'
import { asCall, useAction, type CmdName, type CommandCall } from './cmd'
import { FormKeys } from './form-keys'

import type { ChatLaunch as Launch } from '../api/roster'

// The `chat` sends awaiting their outcome, by the launch's key: they outlive the form that sent them.
const sends = new Set<string>()
const sendWatchers = new Set<() => void>()
// The `onDone` last drawn per key, so a reopened form takes the outcome of an earlier one's send.
const doneOf = new Map<string, (ok: boolean) => void>()

const markSend = (key: string, on: boolean) => {
  if (on) sends.add(key)
  else sends.delete(key)
  sendWatchers.forEach(l => l())
}

const watchSends = (l: () => void) => {
  sendWatchers.add(l)
  return () => void sendWatchers.delete(l)
}

export const useChatSending = (key: string) => useSyncExternalStore(watchSends, () => sends.has(key))

// The command's outcome; false too when patrol restarted and left none.
const outcomeOf = (id: string) =>
  new Promise<boolean>(resolve => {
    let token: string | undefined
    const stop = watchBoard(b => {
      token ??= b.token
      const o = b.outcomes?.find(x => x.id === id)
      if (!o && b.token === token) return
      stop()
      resolve(!!o?.ok)
    })
  })

async function sendChat(key: string, args: Parameters<typeof startChat>[0], files: File[]) {
  markSend(key, true)
  const s = await startChat(args, files)
  const ok = s.ok && s.id ? await outcomeOf(s.id) : s.ok
  markSend(key, false)
  doneOf.get(key)?.(ok)
}

export type BrowserMode = 'none' | 'chrome' | 'cmux'

const BROWSERS: { id: BrowserMode; label: string; title: string }[] = [
  { id: 'none', label: 'None', title: 'No browser tools' },
  { id: 'chrome', label: 'Chrome', title: 'Start claude with --chrome' },
  {
    id: 'cmux',
    label: 'cmux browser',
    title: "The cmux browser tools and patrol cmux shot, for other pages than patrol's own",
  },
]

const modeLabel = (m: string) => m.replace(/^\//, '') || 'Chat'

const dedupe = (...lists: (string[] | undefined)[]) => [...new Set(lists.flatMap(l => l ?? []))]

const LABEL = 'pb-1 text-meta text-faint'

// A choice under its label; in Bridge the label stands beside it, in accent while the choice has the focus.
function Field({ label, as: Tag = 'div', children }: { label: string; as?: 'div' | 'label'; children: ReactNode }) {
  const panel = usePanel()
  return (
    <Tag className={panel ? 'block pb-2.5' : 'group/field flex items-start gap-3 pb-2'}>
      <div
        className={panel ? LABEL : 'w-16 flex-none pt-1.5 text-meta text-faint group-focus-within/field:text-accent'}
      >
        {label}
      </div>
      <div className={panel ? undefined : 'min-w-0 flex-1'}>{children}</div>
    </Tag>
  )
}

type SegmentsProps = {
  label: string
  options: { id: string; label: string; title?: string }[]
  value: string
  onChange: (v: string) => void
  hint?: string
  fit?: boolean // as wide as its options need in Bridge
  tabs?: boolean // drawn as a strip of tabs, its label for the screen reader alone
}

// One choice of a few; in Bridge the ring of the focus is around the whole group.
export function Segments({ label, options, value, onChange, hint, fit, tabs }: SegmentsProps) {
  const panel = usePanel()
  const segment = (on: boolean, i: number) =>
    clsx(
      'h-7 min-w-0 cursor-pointer truncate text-12 outline-none',
      panel && 'focus-visible:ring-2 focus-visible:ring-accent/60 focus-visible:ring-inset',
      panel && 'px-2',
      !panel && (fit ? 'px-4' : 'px-1'),
      i > 0 && 'border-l border-line',
      on ? 'bg-accent font-medium text-[var(--on-accent)]' : 'text-mute hover:bg-hover',
    )
  const tab = (on: boolean) =>
    clsx(
      'h-6 cursor-pointer rounded px-2 text-12h outline-none',
      on ? 'bg-accent/15 text-accent' : 'text-mute hover:bg-hover hover:text-fg',
    )
  const group = (
    <div
      role="radiogroup"
      aria-label={label}
      className={clsx(
        tabs
          ? 'flex w-fit flex-wrap items-center gap-0.5 rounded'
          : 'grid auto-cols-fr grid-flow-col overflow-hidden rounded-lg border border-line',
        !tabs && fit && !panel && 'w-fit max-w-full',
        !panel && 'has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-accent',
      )}
    >
      {options.map((o, i) => (
        <button
          key={o.id}
          type="button"
          role="radio"
          aria-checked={o.id === value}
          title={o.title}
          onClick={() => onChange(o.id)}
          className={tabs ? tab(o.id === value) : segment(o.id === value, i)}
        >
          {o.label}
        </button>
      ))}
    </div>
  )
  if (tabs)
    return (
      <>
        <div className="border-b border-line px-2 py-1.5">{group}</div>
        {hint && <div className="px-3 py-1.5 text-meta break-words text-mute">{hint}</div>}
      </>
    )
  return (
    <Field label={label}>
      {group}
      {hint && <div className="pt-1 text-meta break-words text-mute">{hint}</div>}
    </Field>
  )
}

function PickOne({
  label,
  all,
  value,
  onChange,
}: {
  label: string
  all: string[]
  value?: string
  onChange: (v: string) => void
}) {
  if (all.length < 2) return <span />
  return (
    <select
      aria-label={label}
      value={value}
      onChange={e => onChange(e.target.value)}
      className="h-7 min-w-0 cursor-pointer rounded-lg border border-line bg-bg px-2 text-12 outline-none focus:border-accent/60"
    >
      {all.map(v => (
        <option key={v} value={v}>
          {v}
        </option>
      ))}
    </select>
  )
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  const panel = usePanel()
  return (
    <div className={clsx('flex py-0.5 text-12', panel ? 'gap-2' : 'gap-3')}>
      <span className={clsx('flex-none text-faint', panel ? 'w-14' : 'w-16')}>{label}</span>
      <span className="min-w-0 flex-1 break-words text-fg">{children}</span>
    </div>
  )
}

export type NameField = { label: string; placeholder: string }

function NameInput({ field, value, onChange }: { field: NameField; value: string; onChange: (v: string) => void }) {
  return (
    <Field label={field.label} as="label">
      <input
        type="text"
        value={value}
        placeholder={field.placeholder}
        spellCheck={false}
        autoComplete="off"
        onChange={e => onChange(e.target.value)}
        className="h-7 w-full min-w-0 rounded-lg border border-line bg-bg px-2 font-mono text-12 outline-none placeholder:text-faint focus:border-accent/60"
      />
    </Field>
  )
}

function RepoPick({ all, picked, onPick }: { all: string[]; picked: string[]; onPick: (p: string[]) => void }) {
  const panel = usePanel()
  return (
    <Field label="Repos">
      <div
        role="group"
        aria-label="Repos"
        className="max-h-40 overflow-x-hidden overflow-y-auto rounded-lg border border-line px-2 py-1"
      >
        {all.map(r => (
          <label
            key={r}
            className={clsx(
              'flex cursor-pointer items-center gap-2 py-0.5 font-mono text-12 text-fg',
              !panel && '-mx-1 rounded px-1 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-accent',
            )}
          >
            <input
              type="checkbox"
              checked={picked.includes(r)}
              onChange={e => onPick(e.target.checked ? [...picked, r] : picked.filter(p => p !== r))}
              // The margin keeps the ring of the row in sight as the focus scrolls to it.
              className={clsx(
                'size-3.5 flex-none cursor-pointer accent-[var(--accent)]',
                !panel && 'scroll-my-2 outline-none',
              )}
            />
            <span className="min-w-0 truncate">{r}</span>
          </label>
        ))}
      </div>
    </Field>
  )
}

// The choice of a model and an effort: two selects in one row, in Bridge a row of segments each.
function Ladder({
  launch,
  model,
  effort,
  onModel,
  onEffort,
  fit,
}: Pick<ChatLaunchPanelProps, 'model' | 'effort' | 'onModel' | 'onEffort'> & { launch: Launch; fit?: boolean }) {
  const panel = usePanel()
  if (launch.models.length < 2 && launch.efforts.length < 2) return null
  if (!panel) {
    const options = (all: string[]) => all.map(id => ({ id, label: id }))
    return (
      <>
        {launch.models.length > 1 && (
          <Segments label="Model" options={options(launch.models)} value={model ?? ''} onChange={onModel} fit={fit} />
        )}
        {launch.efforts.length > 1 && (
          <Segments
            label="Effort"
            options={options(launch.efforts)}
            value={effort ?? ''}
            onChange={onEffort}
            fit={fit}
          />
        )}
      </>
    )
  }
  return (
    <div className="pb-2.5">
      <div className={LABEL}>Model · Effort</div>
      <div className="grid grid-cols-2 gap-2">
        <PickOne label="Model" all={launch.models} value={model} onChange={onModel} />
        <PickOne label="Effort" all={launch.efforts} value={effort} onChange={onEffort} />
      </div>
    </div>
  )
}

// A menu's typeahead, arrows and Tab handling never reach the controls inside the panel; only Escape does.
const keepKeys = (e: KeyboardEvent) => {
  if (e.key !== 'Escape') e.stopPropagation()
}

type ChatLaunchPanelProps = {
  launch?: Launch
  modes?: string[]
  mode: string
  onMode: (m: string) => void
  hints?: Record<string, string> // a line per mode, shown under Mode
  browser?: BrowserMode // shows the browser choice
  onBrowser: (b: BrowserMode) => void
  browsers?: BrowserMode[] // the browser choices shown; all when unset
  name?: NameField // shows a text field whose value is the command's branch
  nameValue?: string
  onName?: (v: string) => void
  repos?: string[] // shows a pick of these repos; Start waits for one
  picked?: string[]
  onPick?: (p: string[]) => void
  model?: string
  effort?: string
  onModel: (m: string) => void
  onEffort: (e: string) => void
  resume?: boolean // shows the Continue / Fresh choice: an old conversation exists
  fresh?: boolean // Fresh is picked: Start opens a new conversation
  onFresh?: (f: boolean) => void
  files?: string[]
  inline?: boolean // stands in a form that has its own keys, the mode choice included
  startLabel?: string
  why?: string // Start is off, the reason; '' without one
  opener?: RefObject<HTMLElement | null> // FormKeys'
  onCancel?: () => void // no Cancel without it
  onStart: () => void
}

const START =
  'inline-flex cursor-pointer items-center rounded-lg bg-accent text-12 font-medium text-[var(--on-accent)] ring-offset-2 ring-offset-panel hover:brightness-110 focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none'
const START_OFF =
  'disabled:cursor-not-allowed disabled:opacity-50 disabled:hover:brightness-100 aria-disabled:cursor-not-allowed aria-disabled:opacity-50 aria-disabled:hover:brightness-100'

// The popover's body: what the chat starts with and the choices before Start. Plain elements, so the kit draws it on its own.
export function ChatLaunchPanel({
  launch,
  modes,
  mode,
  onMode,
  hints,
  browser,
  onBrowser,
  browsers,
  name,
  nameValue = '',
  onName,
  repos,
  picked = [],
  onPick,
  model,
  effort,
  onModel,
  onEffort,
  resume,
  fresh,
  onFresh,
  files,
  inline,
  startLabel,
  why: whyProp,
  opener,
  onCancel,
  onStart,
}: ChatLaunchPanelProps) {
  const panel = usePanel()
  const context = dedupe(launch?.files, files)
  const why = whyProp ?? (repos && picked.length === 0 ? 'Pick a repo first' : undefined)
  const off = why !== undefined
  const shown = browsers ? BROWSERS.filter(b => browsers.includes(b.id)) : BROWSERS
  const ladder = launch?.efforts ?? []
  const bound = ladder.length > 1 ? ` (floor ${ladder[0]}, ceiling ${ladder[ladder.length - 1]})` : ''
  const buttons = (
    <div
      data-form-row={onCancel ? '' : undefined}
      className={clsx('flex items-center gap-2', !inline && 'mt-3 justify-end')}
    >
      {!inline && onCancel && <CancelButton onCancel={onCancel} />}
      {/* Off in Bridge it stays a stop of the form's keys, which read out why. */}
      <button
        type="button"
        data-form-send
        onClick={() => {
          if (!off) onStart()
        }}
        disabled={off && panel}
        aria-disabled={(off && !panel) || undefined}
        title={why || undefined}
        className={clsx(START, START_OFF, inline ? 'h-8 px-3.5' : 'h-7 px-3')}
      >
        {startLabel ?? (modes && mode ? 'Start ' + modeLabel(mode) : 'Start')}
      </button>
      {inline && onCancel && <CancelButton onCancel={onCancel} />}
    </div>
  )
  const body = (
    <>
      {repos && <RepoPick all={repos} picked={picked} onPick={p => onPick?.(p)} />}
      {name && <NameInput field={name} value={nameValue} onChange={v => onName?.(v)} />}
      {modes && !inline && (
        <Segments
          label="Mode"
          options={modes.map(m => ({ id: m, label: modeLabel(m) }))}
          value={mode}
          onChange={onMode}
          hint={hints?.[mode]}
        />
      )}
      {browser && (
        <Segments
          label="Browser"
          options={shown}
          value={browser}
          onChange={v => onBrowser(shown.find(b => b.id === v)?.id ?? browser)}
          fit={inline}
        />
      )}
      {resume && (
        <Segments
          label="Conversation"
          options={[
            { id: 'continue', label: 'Continue', title: 'Continue the last conversation' },
            { id: 'fresh', label: 'Fresh', title: 'Start with only what patrol gives at first launch' },
          ]}
          value={fresh ? 'fresh' : 'continue'}
          onChange={v => onFresh?.(v === 'fresh')}
          fit={inline}
        />
      )}
      {launch && (
        <Ladder launch={launch} model={model} effort={effort} onModel={onModel} onEffort={onEffort} fit={inline} />
      )}
      {inline && buttons}
      {launch && (
        <div className={clsx('border-t border-line pt-2', inline && 'mt-2.5')}>
          <div className="pb-1 text-label tracking-wide text-faint uppercase">Starts with</div>
          <Fact label="Model">{[model, effort].filter(Boolean).join(' · ') + bound}</Fact>
          {!browser && launch.browser === 'cmux' && <Fact label="Browser">cmux browser</Fact>}
          {!resume && <Fact label="Session">Fresh start</Fact>}
          {!!launch.mcp?.length && <Fact label="MCP">{launch.mcp.join(', ')}</Fact>}
          {!!launch.skills?.length && <Fact label="Skills">{launch.skills.join(', ')}</Fact>}
          {context.length > 0 && (
            <Fact label="Context">
              {context.map(f => (
                <div key={f} className="font-mono text-meta">
                  {f}
                </div>
              ))}
            </Fact>
          )}
        </div>
      )}
      {!inline && buttons}
    </>
  )
  if (inline) return <div>{body}</div>
  // The key line runs to the sides of the popover's padding.
  return (
    <div role="presentation" onKeyDown={keepKeys} className="-mx-3">
      <FormKeys send="start" opener={opener}>
        <div className={clsx('px-3', !panel && 'pb-3')}>{body}</div>
      </FormKeys>
    </div>
  )
}

const CancelButton = ({ onCancel }: { onCancel: () => void }) => (
  <button
    type="button"
    onClick={onCancel}
    className="inline-flex h-7 cursor-pointer items-center rounded-lg border border-line px-2.5 text-12 text-mute hover:bg-hover focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none"
  >
    Cancel
  </button>
)

function Glyph({ busy, ok, icon }: { busy: boolean; ok: boolean; icon?: ReactNode }) {
  if (busy) return <Loader2 className="size-3.5 animate-spin" />
  return ok ? <Check className="size-3.5" /> : icon
}

export type ChatCommand =
  'chat' | 'task-chat' | 'repos-chat' | 'worktree-chat' | 'agent-chat' | 'agent-sketch' | 'issue-sketch' | 'review-chat'

type Fields = Record<string, unknown>

type Picks = { mode?: string; web?: BrowserMode; model?: string; effort?: string; opened?: boolean }

const NO_PICKS: Picks = {}

// A kept pick the launch no longer offers falls back to the default.
const offered = <T,>(v: T | undefined, all?: T[]) => (v !== undefined && all?.includes(v) ? v : undefined)

type ChatLaunchProps = {
  cmd: ChatCommand
  args?: Fields // the fields besides the picks
  argsOf?: (mode: string) => Fields // the fields for the picked mode; wins over `args`
  label: string
  iconOnly?: boolean // the label is the tip and aria-label, not text
  icon?: ReactNode
  cap?: ReactNode // the key that opens it, after its label
  launch?: Launch // what the chat starts with: the member's `chat`
  browser?: BrowserMode // shows the browser choice, this one picked at every open
  browsers?: BrowserMode[] // the browser choices shown; all when unset
  name?: NameField // a text field, empty at every open, whose trimmed value is the `branch` field
  repos?: string[] // a pick, empty at every open, whose picked ones are the `repos` field
  modes?: string[] // shows the mode choice; the first is picked at every open, '' reads Chat
  hints?: Record<string, string> // a line per mode, shown under Mode
  keep?: string // stores the picks under this key, with a Start beside the trigger, until Cancel or a successful Start
  resume?: boolean // shows the Continue / Fresh choice, Continue at every open; Fresh starts a new conversation
  files?: string[] // context the caller adds to the launch's own
  uploads?: File[] // files a `chat` starts with: Start posts them with the fields
  inert?: boolean
  title?: string // the reason when inert, else the button's tip
  start?: StartScope
  size?: 'sm' | 'md'
  className?: string
  onDone?: (ok: boolean) => void // a `chat` calls it with its outcome, even after the form closed
  onClose?: (cancelled: boolean) => void // the popover closed; cancelled by Esc or Cancel
  open?: boolean // the popover's state when the caller holds it, to open it from a `⋯` row
  onOpenChange?: (open: boolean) => void
  anchor?: boolean // a hidden trigger: the popover opens only through `open`
  inline?: boolean // the panel in place, inside a FormKeys that draws the mode choice; a Cancel only with `onClose`
}

// The one way to start a chat: a minimal button whose popover shows what the chat starts with and lets the user pick
// its model, effort, browser and mode before Start. Every open starts from the defaults, save the picks `keep` holds.
export function ChatLaunch({
  cmd,
  args,
  argsOf,
  label,
  iconOnly,
  icon,
  cap,
  launch,
  browser,
  browsers,
  name,
  repos,
  modes,
  hints,
  keep,
  resume,
  files,
  uploads,
  inert: inertProp,
  title,
  start,
  size = 'sm',
  className,
  onDone,
  onClose,
  open: openProp,
  onOpenChange,
  anchor,
  inline,
}: ChatLaunchProps) {
  const can = useAvailable(start)
  const panel = usePanel()
  const opener = useRef<HTMLElement>(null)
  const [shown, setOpen] = useState(false)
  const open = openProp ?? shown
  const [stored, setStored] = usePersistent(keep ?? 'chat:none', NO_PICKS)
  const [local, setLocal] = useState(NO_PICKS)
  const picks = keep ? stored : local
  const setPicks = keep ? setStored : setLocal
  const choose = (p: Picks) => setPicks(prev => ({ ...prev, ...p }))
  const [fresh, setFresh] = useState(false)
  const [typed, setTyped] = useState('')
  const [picked, setPicked] = useState<string[]>([])
  const web = offered(picks.web, browsers ?? BROWSERS.map(b => b.id)) ?? browser ?? 'none'
  const mode = offered(picks.mode, modes) ?? modes?.[0] ?? ''
  const model = offered(picks.model, launch?.models) ?? launch?.model
  const effort = offered(picks.effort, launch?.efforts) ?? launch?.effort
  const fields: Fields = { ...(argsOf ? argsOf(mode) : args) }
  if (name) fields.branch = typed.trim()
  if (repos) fields.repos = repos.filter(r => picked.includes(r))
  if (model) fields.model = model
  if (effort) fields.effort = effort
  if (browser) fields.browser = web
  if (resume && fresh) fields.session = 'new'
  const call: CommandCall<CmdName> = asCall(cmd, fields) ?? { cmd: '' }
  const a = useAction(call.cmd, call.args)
  const key = keep ?? cmd
  const sending = useChatSending(key)
  const busy = a.busy || sending
  const inert = !!inertProp || !can.ok
  const tip = can.ok ? title : can.reason
  const off = inert || busy
  const finish = (ok: boolean) => {
    if (ok && keep) setStored(NO_PICKS)
    onDone?.(ok)
  }
  useEffect(() => {
    if (cmd === 'chat') doneOf.set(key, finish)
  })
  const fire = async () => {
    if (call.cmd !== 'chat') return finish(await a.fire())
    await sendChat(key, call.args ?? {}, uploads ?? [])
  }
  const sized = size === 'sm' ? 'h-7 text-12' : 'h-8 text-body'
  const trigger = (
    <button
      type="button"
      title={tip}
      aria-label={iconOnly ? label : undefined}
      aria-disabled={off || undefined}
      aria-hidden={anchor || undefined}
      tabIndex={anchor ? -1 : undefined}
      onClick={e => e.stopPropagation()}
      className={clsx(
        anchor && 'pointer-events-none absolute size-0 overflow-hidden opacity-0',
        'inline-flex items-center gap-1.5 rounded-lg border border-line bg-panel font-medium whitespace-nowrap transition-all select-none',
        sized,
        iconOnly && (size === 'sm' ? 'w-7' : 'w-8') + ' justify-center px-0',
        !iconOnly && (size === 'sm' ? 'px-2.5' : 'px-3'),
        inert ? 'cursor-not-allowed text-mute' : 'cursor-pointer text-fg hover:bg-hover data-[state=open]:bg-hover',
        busy && 'cursor-progress',
        className,
      )}
    >
      <Glyph busy={busy} ok={a.phase === 'ok'} icon={icon} />
      {!iconOnly && label}
      {!iconOnly && <ChevronDown className="size-3 text-faint" />}
      {!iconOnly && cap}
      {inert && tip && <span className="sr-only"> ({tip})</span>}
    </button>
  )
  const escaped = useRef(false)
  const toggle = (o: boolean, cancelled = escaped.current) => {
    escaped.current = false
    if (!o) onClose?.(cancelled)
    setLocal(NO_PICKS)
    setFresh(false)
    setTyped('')
    setPicked([])
    if (o && keep) choose({ opened: true })
    setOpen(o)
    onOpenChange?.(o)
  }
  const startKept = keep && picks.opened && !open && (
    <button
      type="button"
      title={tip}
      aria-disabled={off || undefined}
      onClick={e => {
        e.stopPropagation()
        if (!off) void fire()
      }}
      className={clsx(
        'inline-flex items-center rounded-lg border px-3 font-medium whitespace-nowrap select-none',
        sized,
        inert ? 'cursor-not-allowed border-line text-mute' : 'border-transparent bg-accent text-[var(--on-accent)]',
        !off && 'cursor-pointer hover:brightness-110',
        busy && 'cursor-progress',
      )}
    >
      {modes ? 'Start ' + modeLabel(mode) : 'Start'}
      {inert && tip && <span className="sr-only"> ({tip})</span>}
    </button>
  )
  const drawn = {
    launch,
    modes,
    mode,
    onMode: (m: string) => choose({ mode: m }),
    hints,
    browser: browser && web,
    onBrowser: (b: BrowserMode) => choose({ web: b }),
    browsers,
    name,
    nameValue: typed,
    onName: setTyped,
    repos,
    picked,
    onPick: setPicked,
    model,
    effort,
    onModel: (m: string) => choose({ model: m }),
    onEffort: (e: string) => choose({ effort: e }),
    resume,
    fresh,
    onFresh: setFresh,
    files,
  }
  if (inline)
    return (
      <ChatLaunchPanel
        {...drawn}
        inline
        startLabel={'Start ' + (modes ? modeLabel(mode) : label)}
        why={off ? (inert && tip) || (busy ? 'Starting' : '') : undefined}
        onCancel={onClose && (() => onClose(true))}
        onStart={() => void fire()}
      />
    )
  if (off)
    return (
      <>
        {trigger}
        {startKept}
      </>
    )
  const menu = (
    <DM.Root modal={false} open={open} onOpenChange={o => toggle(o)}>
      <DM.Trigger asChild>{trigger}</DM.Trigger>
      <DM.Portal>
        <DM.Content
          align="start"
          sideOffset={6}
          collisionPadding={8}
          updatePositionStrategy="always"
          onClick={e => e.stopPropagation()}
          onEscapeKeyDown={e => {
            if (!panel && (e.repeat || composing(e))) e.preventDefault()
            else escaped.current = true
          }}
          onCloseAutoFocus={e => {
            const to = opener.current
            opener.current = null
            if (panel || !to?.isConnected) return
            e.preventDefault()
            const at = document.activeElement
            if (!at || at === document.body) to.focus({ preventScroll: true })
          }}
          aria-label={label + ' launch'}
          className={clsx(
            'z-50 w-[min(26rem,calc(100vw-1rem))] rounded-xl border border-line bg-panel px-3 pt-3 shadow-2xl shadow-black/20 motion-safe:data-[state=open]:animate-[pop_.12s_ease-out]',
            // The sticky key line stops at the bottom padding, so Bridge has none.
            panel && 'pb-3',
            !panel &&
              'max-h-[var(--radix-dropdown-menu-content-available-height)] scroll-pb-12 overflow-x-hidden overflow-y-auto',
          )}
        >
          <ChatLaunchPanel
            {...drawn}
            opener={opener}
            onCancel={() => {
              setPicks(NO_PICKS)
              toggle(false, true)
            }}
            onStart={() => {
              toggle(false, false)
              void fire()
            }}
          />
        </DM.Content>
      </DM.Portal>
    </DM.Root>
  )
  return (
    <>
      {menu}
      {startKept}
    </>
  )
}
