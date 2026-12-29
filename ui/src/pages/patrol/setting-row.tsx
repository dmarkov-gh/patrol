import type { FocusEvent, MouseEvent, ReactNode } from 'react'

import clsx from 'clsx'
import { Pencil } from 'lucide-react'
import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from 'react'

import { unavailable } from '../../app/key-echo'
import { anchorKey, ConfigEdit, useConfigFlip } from '../../features/app'
import { autoOff } from '../../features/docker'
import { SEG_BOX, segCls } from '../../features/pins'
import { LAN_WARNING, lanFixture, remoteFixture, TAILNET_NO_HOST, TAILNET_WARNING } from '../../features/remote'
import { fixtureState } from '../../fixtures/fixture'
import { isDry, MAC_ONLY, phoneWhy, runNamed } from '../../lib/api'
import { useAvailable, useBoard, usePersistent } from '../../lib/store'
import { parseTheme } from '../../lib/theme'
import { asCall, boardTarget, useArm } from '../../ui/cmd'
import { useRecordRow, type RecordRow } from '../../ui/desk-keys'
import { Empty } from '../../ui/section'
import { Skeleton } from '../../ui/skeleton'
import { Switch } from '../../ui/switch'
import { Failed } from '../columns-parts'
import { dependantsOf, macOnly } from './feature'
import { settingId, type SettingEditing } from './setting-keys'
import { cut, Line, useCells } from './setting-line'
import {
  choicesOf,
  defaultOf,
  foldEntries,
  isEmpty,
  linkWords,
  onOff,
  settingGroups,
  shownValue,
  signsOf,
  standsFor,
  switchValue,
  THEME_DEFAULT,
  THEME_DOC,
  THEME_NAME,
  THEMES,
  valueText,
  WAITS,
  type SettingFold,
  type SettingGroup,
  type SettingKey,
} from './settings-model'

import type { ConfigGrant, ConfigView, LinkRow, ProfileRoute, SwitchRow } from '../../api/web'
import type { ConfigRead } from '../../features/app'
import type { Board } from '../../lib/types'
import type { DeskAct } from '../../ui/desk'

const ON = 'on'
const OFF = 'off'
const RUNNING = 'The last change is still running'
const EDIT_FILE = 'Edit config.yml to change it'
const EDGE = 'border-t border-line'

type FrameProps = {
  id: string
  row: RecordRow
  name: string
  anchor?: string
  editing?: SettingEditing
  onLeave?: (e: FocusEvent<HTMLElement>) => void
  children: ReactNode
}

const pressed = (e: MouseEvent<HTMLElement>) =>
  e.currentTarget.matches('[data-record-row]') && e.target instanceof Element && !!e.target.closest('button, a')

// A row takes the focus on the click, not on the mouse down: the row that loses it cuts its texts, which would move this
// one from under the pointer before the click.
const CLICKS = {
  onMouseDown: (e: MouseEvent<HTMLElement>) => {
    if (pressed(e)) e.preventDefault()
  },
  onClickCapture: (e: MouseEvent<HTMLElement>) => {
    if (pressed(e) && !e.currentTarget.contains(document.activeElement)) e.currentTarget.focus({ preventScroll: true })
  },
}

// One setting as a stop of the arrows; the row an `anchor` names carries it as its id.
const Frame = ({ id, row, name, anchor, editing, onLeave, children }: FrameProps) => (
  <div
    {...useRecordRow(row)}
    {...CLICKS}
    id={anchor}
    data-anchored={anchor && ''}
    data-act-name={name}
    data-setting={id}
    role="presentation"
    onFocus={() => editing?.onFocus(id)}
    onBlur={e => {
      if (!(e.relatedTarget instanceof Node && e.currentTarget.contains(e.relatedTarget))) onLeave?.(e)
    }}
    className={clsx(
      'group/setting',
      EDGE,
      editing && 'has-[input:focus]:bg-accent/12 has-[input:focus]:shadow-[inset_2px_0_0_var(--color-accent)]',
    )}
  >
    {children}
  </div>
)

type Choice = SwitchRow['values'][number]

// What stands between a press and the change: `off` why it cannot be, `ask` what the second press confirms.
type Guard = { off?: string; ask?: string }

const levelOf = (v: string) => Number(v) || 0

function enableGuard(b: Board, name: string, to: string): Guard {
  const f = b.features?.find(x => x.name === name)
  const by = f?.off_by
  if (by && by !== name)
    return { off: f.new ? `Off: ${by} is new and waits to be turned on` : `Off: you turned off ${by}` }
  if (to !== OFF) return {}
  if (macOnly(name)) return { off: MAC_ONLY }
  const held = dependantsOf(b.features ?? [], name)
  return { ask: held.length ? 'Turn off also holds ' + held.join(', ') : 'Turn off ' + name }
}

function remoteGuard(b: Board, key: string): Guard {
  if (key === 'remote-tailnet') return b.remote?.host ? { ask: TAILNET_WARNING } : { off: TAILNET_NO_HOST }
  const lan = b.remote?.lan
  if (!lan?.made) return { off: 'No LAN certificate yet. Make one on the remote feature.' }
  if (lan.name_now) return { off: 'This Mac was renamed. Make a new LAN certificate on the remote feature.' }
  return { ask: LAN_WARNING }
}

function guardOf(b: Board, row: SwitchRow, from: string, to: Choice): Guard {
  const phone = phoneWhy(to.command ?? '')
  if (phone) return { off: phone }
  switch (row.key) {
    case 'enable':
      return enableGuard(b, row.feature, to.value)
    case 'docker-power':
    case 'kind-power':
      return { off: autoOff(b, row.feature) }
    case 'remote-tailnet':
    case 'remote-lan':
      return to.value === ON ? remoteGuard(b, row.key) : {}
    case 'deputy-level':
      return levelOf(to.value) > levelOf(from)
        ? { ask: `At level ${to.value} the deputy answers more asks for you` }
        : {}
  }
  return {}
}

type Sent = { to: string; from: string; cmd: string; target: string; seen?: number }

// The last change sent: the control shows it until the switch moves, and is busy until its command ends.
function useSent(value: string) {
  const commands = useBoard()?.commands
  const [sent, setSent] = useState<Sent>()
  const entry = sent && commands?.find(c => c.cmd === sent.cmd && (c.target ?? '') === sent.target)
  const ended = !!entry && entry.ts !== sent.seen && (entry.state === 'done' || entry.state === 'failed')
  const gone = !!sent && (sent.from !== value || (ended && entry.state === 'failed'))
  if (gone) setSent(undefined)
  const send = async (to: Choice) => {
    const cmd = to.command ?? ''
    const call = asCall(cmd, to.args)
    const target = (call && boardTarget(call.cmd, call.args)) ?? ''
    const seen = commands?.find(c => c.cmd === cmd && (c.target ?? '') === target)?.ts
    setSent({ to: to.value, from: value, cmd, target, seen })
    const ok = await runNamed(cmd, to.args)
    if (!ok || isDry()) setSent(undefined)
  }
  const held = gone ? undefined : sent
  return { shown: held?.to ?? value, busy: !!held && !ended, send }
}

// Keeps the focus with a control the press replaced.
function useKept(armed: boolean) {
  const box = useRef<HTMLSpanElement>(null)
  const pressed = useRef(false)
  useLayoutEffect(() => {
    if (!pressed.current || document.activeElement !== document.body) return
    pressed.current = false
    const to = box.current?.closest<HTMLElement>('[data-record-row]') ?? box.current?.querySelector('button')
    to?.focus({ preventScroll: true })
  }, [armed])
  const press = () => {
    pressed.current = true
  }
  return { box, press }
}

type SegProps = {
  label: string
  options: { value: string; label: string; off?: string }[]
  value: string
  onPick: (value: string) => void
}

const Segments = ({ label, options, value, onPick }: SegProps) => (
  <span role="radiogroup" aria-label={label} className={clsx(SEG_BOX, 'w-fit')}>
    {options.map(o => (
      <button
        key={o.value}
        type="button"
        role="radio"
        aria-checked={value === o.value}
        disabled={!!o.off}
        title={o.off}
        onClick={() => onPick(o.value)}
        className={clsx(
          'h-6 cursor-pointer px-2 text-12h font-medium disabled:cursor-default phone:h-9 phone:px-3',
          segCls(value === o.value),
        )}
      >
        {o.label}
      </button>
    ))}
  </span>
)

// The board and the row under the preview's ?state=remote-*: an entry's file is there only while it is off its default.
function staged(b: Board, row: SwitchRow): [Board, SwitchRow] {
  const remote = row.feature === 'remote' && fixtureState()?.startsWith('remote-') && remoteFixture(b.remote)
  if (!remote) return [b, row]
  const now = { ...b, remote: lanFixture(remote) }
  return [now, row.key === 'enable' ? row : { ...row, set: switchValue(now, row) !== row.default }]
}

type SwitchProps = { b: Board; row: SwitchRow; anchor?: string; editing?: SettingEditing }

// A setting kept outside config.yml: Enter or a click changes it, one that needs a second press asks in the row.
function SwitchLine({ b: board, row: read, editing }: SwitchProps) {
  const cells = useCells()
  const [b, row] = staged(board, read)
  const { ok, reason } = useAvailable()
  const value = switchValue(b, row)
  const { shown, busy, send } = useSent(value)
  const choices = choicesOf(row)
  const next = choices[(choices.findIndex(c => c.value === shown) + 1) % choices.length]
  const [asked, setAsked] = useState<Choice>()
  const to = asked ?? next
  const guard = (c: Choice): Guard => (ok ? guardOf(b, row, shown, c) : { off: reason ?? 'Not available now' })
  const ask = guard(to).ask
  const confirm = useRef<HTMLButtonElement>(null)
  const { armed: arms, arm, disarm } = useArm(ask, false, confirm)
  const armed = arms && !!ask && !guard(to).off
  const { box, press } = useKept(armed)
  const reset = useEffectEvent(disarm)
  useEffect(() => reset(), [value])

  const change = (c: Choice) => {
    if (busy) return unavailable(RUNNING)
    const { off, ask: second } = guard(c)
    if (off) return unavailable(off, 'idle')
    if (c.value === shown) return
    if (second && !(armed && c.value === to.value)) {
      setAsked(c)
      return arm()
    }
    disarm()
    void send(c)
  }
  const pick = (v: string) => {
    press()
    const c = choices.find(x => x.value === v)
    if (c) change(c)
  }
  const enter = () => change(armed ? to : next)

  const flips = choices.length === 2 && choices.every(c => c.value === ON || c.value === OFF)
  const why = guard(next).off
  const acts = choices.map((c): DeskAct => ({
    label: c.value,
    checked: c.value === shown,
    disabled: guard(c).off,
    onSelect: () => change(c),
  }))
  const control = () => {
    if (armed)
      return (
        <button
          ref={confirm}
          type="button"
          data-armed="you"
          title={ask}
          onClick={() => {
            press()
            change(to)
          }}
          className="t-you h-6 cursor-pointer rounded-lg bg-[var(--t)] px-2.5 text-12h font-medium text-[var(--on-t)] phone:h-9"
        >
          Confirm
        </button>
      )
    if (flips)
      return (
        <Switch
          small
          label={row.key}
          on={shown === ON}
          busy={busy}
          disabled={!!why}
          title={why}
          onChange={() => pick(next.value)}
        />
      )
    const options = choices.map(c => ({ value: c.value, label: c.value, off: guard(c).off }))
    return <Segments label={row.key} options={options} value={shown} onPick={pick} />
  }
  const noted = (text: string) => {
    if (cells) return text + ' · ⏎ again confirms, esc drops'
    return text + (text.endsWith('.') ? '' : '.') + ' Tap Confirm.'
  }
  const barred = !cells && ok && why ? <span className="text-mute">{why}</span> : undefined
  return (
    <Frame
      id={settingId(row.feature, row.key)}
      name={row.key}
      row={{ enter, label: armed ? 'confirm' : 'change', acts }}
      editing={editing}
      onLeave={disarm}
    >
      <Line
        name={row.key}
        doc={row.doc}
        fallback={valueText(row.default)}
        signs={signsOf(row)}
        short={armed}
        note={armed && ask ? noted(ask) : barred}
        value={
          <span ref={box} data-row-acts className="flex min-h-5 items-center">
            {control()}
          </span>
        }
      />
    </Frame>
  )
}

// The page's colours: the browser's own choice, which the app shell follows.
function ThemeLine({ editing }: { editing?: SettingEditing }) {
  const [stored, setTheme] = usePersistent<unknown>('theme', undefined)
  const theme = parseTheme(stored)
  const at = THEMES.findIndex(([id]) => id === theme)
  const labelOf = (v: string) => THEMES.find(([id]) => id === v)?.[1] ?? v
  const acts = THEMES.map(([id, label]): DeskAct => ({ label, checked: id === theme, onSelect: () => setTheme(id) }))
  return (
    <Frame
      id={settingId('page', THEME_NAME)}
      name={THEME_NAME}
      row={{ enter: () => setTheme(THEMES[(at + 1) % THEMES.length][0]), label: 'change', acts }}
      editing={editing}
    >
      <Line
        name={THEME_NAME}
        doc={THEME_DOC}
        fallback={labelOf(THEME_DEFAULT)}
        signs={{
          set: stored !== undefined,
          acts: 'instantly',
          store: { kind: 'browser', text: 'browser' },
          edit: false,
        }}
        value={
          <span data-row-acts className="flex">
            <Segments
              label="Theme"
              options={THEMES.map(([value, label]) => ({ value, label }))}
              value={theme}
              onPick={v => setTheme(parseTheme(v))}
            />
          </span>
        }
      />
    </Frame>
  )
}

type Edits = { hash?: string; reload?: () => Promise<ConfigView>; editing?: SettingEditing }

// `name` is the key without its entry's part, empty for the entry itself.
type KeyProps = Edits & { feature: string; row: SettingKey; name?: string; anchor?: string }

const AS_FILE = 'as in the file'
const LINES = 8
const COMMENTED = /^([^'"]*?)((?:^|\s+)#.*)$/

// The YAML of a piece, each of the file's own lines with its number.
function Yaml({ text, line, own, all }: { text: string; line: number; own?: boolean; all: boolean }) {
  const lines = text.split('\n')
  return (
    <pre className="flex flex-col font-mono text-12h">
      {lines.slice(0, all ? undefined : LINES).map((full, i) => {
        const [, code, comment] = COMMENTED.exec(full) ?? [full, full, '']
        const hang = full.length - full.trimStart().length + 2
        return (
          <span key={i} className="flex min-w-0 gap-2">
            <span aria-hidden className="w-8 flex-none text-right text-faint select-none">
              {(own || i === 0) && line + i}
            </span>
            <span
              className="min-w-0 [overflow-wrap:anywhere] whitespace-pre-wrap"
              style={{ paddingLeft: `${hang}ch`, textIndent: `-${hang}ch` }}
            >
              {code}
              {comment && <span className="text-mute">{comment}</span>}
              {'\n'}
            </span>
          </span>
        )
      })}
    </pre>
  )
}

// What the file sets without a form: only the file changes it, a long one unfolds on Enter.
function PieceLine({ feature, row, name = row.key, line, anchor, editing }: KeyProps & { line: number }) {
  const [all, setAll] = useState(false)
  const count = row.value.split('\n').length
  const more = count - LINES
  const long = more > 1
  const place = `config.yml:${line}${row.own && count > 1 ? `–${line + count - 1}` : ''}`
  const turn = () => setAll(!all)
  const itself = row.holds?.find(h => h.key === row.key)
  const folds = { enter: turn, label: all ? 'fold' : 'unfold' }
  return (
    <Frame
      id={settingId(feature, row.key)}
      name={row.key}
      row={long ? folds : { enter: () => unavailable(EDIT_FILE, 'idle'), label: 'change' }}
      anchor={anchor}
      editing={editing}
    >
      <Line
        name={name || AS_FILE}
        keyed
        doc={row.doc}
        value={
          <span className="block truncate font-mono text-mute" title={place}>
            {place}
          </span>
        }
        fallback={itself && shownValue(itself, defaultOf(itself))}
        signs={signsOf(row)}
        waits={row.pending}
        form={
          <div className="mt-1 rounded-lg border border-line bg-raised py-1 pr-2">
            <Yaml text={row.value} line={line} own={row.own} all={all || !long} />
            {long && (
              <button
                type="button"
                data-row-acts
                aria-expanded={all}
                onClick={turn}
                className="ml-10 min-h-6 cursor-pointer text-12h text-accent hover:underline phone:min-h-11"
              >
                {all ? 'Show less' : `Show ${more} more lines`}
              </button>
            )}
          </div>
        }
      />
    </Frame>
  )
}

const flag = (v: string) => onOff(v === 'true')

type FlipProps = KeyProps & { hash: string; reload: () => Promise<ConfigView> }

// A yes/no key: its switch is the value.
function FlipLine({ feature, row, name = row.key, anchor, hash, reload, editing }: FlipProps) {
  const cells = useCells()
  const id = settingId(feature, row.key)
  const { held, turn, askBack, flip, back, refusal } = useConfigFlip({
    section: feature,
    row,
    hash,
    reload,
    keyed: !!editing,
    onArm: editing?.onArm,
  })
  const enter = () => (held ? unavailable(RUNNING) : turn())
  const press = editing?.press?.id === id ? editing.press : undefined
  const take = useEffectEvent((act: 'edit' | 'default') => {
    if (act === 'edit') enter()
    else askBack()
    editing?.onPressed()
  })
  useEffect(() => {
    if (press) take(press.act)
  }, [press])
  const beside = cells ? back : undefined
  const below = cells ? undefined : back
  return (
    <Frame id={id} name={row.key} row={{ enter, label: 'change' }} anchor={anchor} editing={editing}>
      <Line
        name={name}
        keyed
        doc={row.doc}
        value={
          <span data-row-acts className="flex min-h-5 flex-wrap items-center gap-x-3 gap-y-1">
            {flip}
            {beside}
          </span>
        }
        fallback={flag(defaultOf(row))}
        running={row.running === undefined ? undefined : flag(row.running)}
        signs={signsOf(row)}
        waits={row.pending}
        form={
          (below || refusal) && (
            <div data-row-acts className="flex flex-col items-start gap-1 pt-1 text-12h">
              {below}
              {refusal}
            </div>
          )
        }
      />
    </Frame>
  )
}

// A key of config.yml by what changes it: a field, a switch or only the file.
function KeyLine(props: KeyProps) {
  const { row, hash, reload } = props
  if (row.line !== undefined) return <PieceLine {...props} line={row.line} />
  if (row.edit === 'bool' && hash && reload) return <FlipLine {...props} hash={hash} reload={reload} />
  return <ValueLine {...props} />
}

const unchanged = (row: HTMLElement, value: string) => {
  const field = row.querySelector<HTMLInputElement>('[data-config-edit] input')
  return !!field && !field.readOnly && field.value === value
}

// A key of config.yml with its value; one with a form opens its field in the row.
function ValueLine({ feature, row, name = row.key, anchor, hash, reload, editing }: KeyProps) {
  const cells = useCells()
  const id = settingId(feature, row.key)
  const edits = !!row.edit && !!hash && !!reload
  const press = edits && editing?.press?.id === id ? editing.press : undefined
  const [open, setOpen] = useState(false)
  if (press && !open) setOpen(true)
  const form = useRef<HTMLDivElement>(null)
  // A written value closes the form; a focus inside it goes to the row first, as a removed field drops it.
  const written = useEffectEvent(() => {
    const box = form.current
    if (box?.contains(document.activeElement))
      box.closest<HTMLElement>('[data-record-row]')?.focus({ preventScroll: true })
    setOpen(false)
  })
  const was = useRef(row)
  useLayoutEffect(() => {
    if (was.current.value !== row.value || was.current.set !== row.set) written()
    was.current = row
  }, [row])
  const focusField = () => {
    const field = form.current?.querySelector('input')
    field?.focus({ preventScroll: true })
    field?.select()
  }
  const take = useEffectEvent((act: 'edit' | 'default') => {
    form.current?.scrollIntoView?.({ block: 'nearest' })
    if (act === 'edit') focusField()
    else form.current?.querySelector<HTMLElement>('[data-config-default] button')?.click()
    editing?.onPressed()
  })
  // After the effects of the control's own mount, which disarm its button.
  useEffect(() => {
    if (press && open) take(press.act)
  }, [press, open])
  const opened = useEffectEvent(() => {
    if (open && !press) focusField()
  })
  useEffect(() => opened(), [open])

  const enter = () => {
    if (!edits) return unavailable(EDIT_FILE, 'idle')
    if (open) focusField()
    else setOpen(true)
  }
  const signs = signsOf(row)
  const empty = isEmpty(row.value)
  const pencil = edits && !(cells && open) && (
    <button
      type="button"
      title={'Edit ' + row.key}
      aria-label={'Edit ' + row.key}
      aria-expanded={open}
      onClick={() => setOpen(!open)}
      className="-my-1 inline-flex size-6 flex-none cursor-pointer items-center justify-center rounded-md text-mute hover:bg-hover hover:text-fg phone:my-0 phone:size-9"
    >
      <Pencil className="size-3" />
    </button>
  )
  return (
    <Frame
      id={id}
      name={row.key}
      row={{ enter, label: 'change' }}
      anchor={anchor}
      editing={editing}
      onLeave={e => {
        if (cells && e.relatedTarget && unchanged(e.currentTarget, row.value)) setOpen(false)
      }}
    >
      <Line
        name={name}
        keyed
        doc={row.doc}
        fallback={shownValue(row, defaultOf(row))}
        running={row.running === undefined ? undefined : shownValue(row, row.running)}
        signs={edits ? signs : { ...signs, edit: signs.store.kind === 'config' }}
        waits={row.pending}
        value={
          <span className="flex min-w-0 items-center gap-1">
            <span
              title={row.value}
              className={clsx(
                'min-w-0 font-mono',
                cells ? cut() : 'break-words whitespace-pre-wrap',
                empty ? 'text-mute' : 'text-fg',
              )}
            >
              {shownValue(row, row.value)}
            </span>
            {pencil}
          </span>
        }
        form={
          open &&
          edits && (
            <div ref={form} data-row-acts className="text-12h">
              <ConfigEdit
                section={feature}
                row={row}
                hash={hash}
                reload={reload}
                keyed={!!editing}
                onArm={editing?.onArm}
              />
            </div>
          )
        }
      />
    </Frame>
  )
}

export const waitText = (n: number) => `${n} ${WAITS}`
const keysText = (n: number) => `${n} ${n === 1 ? 'key' : 'keys'}`

type FoldProps = Edits & { feature: string; fold: SettingFold; at?: SettingAnchor }

const hitOf = (row: SettingKey, at?: SettingAnchor) => (standsFor(row, at?.key) ? at?.anchor : undefined)

// The keys of one entry behind its name.
function EntryFold({ feature, fold, at, ...edits }: FoldProps) {
  const cells = useCells()
  const entry = fold.entry ?? ''
  const hit = fold.rows.some(r => hitOf(r, at))
  const [open, setOpen] = useState(hit || !fold.folded)
  const flip = () => setOpen(!open)
  const bare = (key: string) => key.slice(entry.length).replace(/^\./, '')
  const mark = useRecordRow({ enter: flip, label: open ? 'fold' : 'unfold' })
  return (
    <>
      <div
        {...mark}
        {...CLICKS}
        data-act-name={entry}
        role="presentation"
        onFocus={() => edits.editing?.onFocus('')}
        className={EDGE}
      >
        <button
          type="button"
          aria-expanded={open}
          tabIndex={'data-record-row' in mark ? -1 : undefined}
          onClick={flip}
          className={clsx(
            'flex w-full cursor-pointer items-center gap-2 px-3 text-left font-mono text-12h hover:bg-hover/60',
            cells ? 'min-h-7' : 'min-h-11',
          )}
        >
          <span aria-hidden className="w-2 flex-none text-10 text-mute">
            {open ? '▾' : '▸'}
          </span>
          <span className="flex min-w-0 flex-1 items-center gap-2 phone:flex-wrap phone:gap-y-0 phone:py-1">
            <span className="min-w-0 flex-1 truncate phone:flex-auto">{entry}</span>
            <span className="flex flex-none items-center gap-2 text-meta">
              {fold.pending > 0 && <span className="text-you">{waitText(fold.pending)}</span>}
              <span className="text-faint">
                {keysText(fold.rows.length)}
                {fold.set > 0 && ` · ${fold.set} set`}
              </span>
            </span>
          </span>
        </button>
      </div>
      {open && (
        <div className="ml-4 border-l border-line">
          {fold.rows.map(r => (
            <KeyLine key={r.key} feature={feature} row={r} name={bare(r.key)} anchor={hitOf(r, at)} {...edits} />
          ))}
        </div>
      )}
    </>
  )
}

function LinkLine({ link, editing }: { link: LinkRow; editing?: SettingEditing }) {
  const cells = useCells()
  const { name, where } = linkWords(link)
  const go = () => location.assign(link.to)
  return (
    <Frame id={settingId(link.feature, link.key)} name={name} row={{ enter: go, label: 'open' }} editing={editing}>
      <a
        data-list-row
        href={link.to}
        title={link.doc}
        className={clsx(
          'flex items-center gap-1.5 px-3 font-mono hover:bg-hover/60',
          cells ? 'min-h-7 text-12h' : 'min-h-11 text-body',
        )}
      >
        <span className="flex-none">{name}</span>
        <span className="min-w-0 truncate font-sans text-mute">· {where} ›</span>
      </a>
    </Frame>
  )
}

const PLAIN = 'px-3 py-1.5 font-mono text-12h break-words'

const GrantLine = ({ grant }: { grant: ConfigGrant }) => (
  <div className={clsx(EDGE, PLAIN)}>
    {grant.capability} <span className="text-mute">{grant.does}</span>
  </div>
)

function RouteLine({ route }: { route: ProfileRoute }) {
  const cells = useCells()
  return (
    <div className={clsx(EDGE, PLAIN, !cells && 'flex flex-col gap-1')}>
      <span>{route.sessions}</span>{' '}
      <span className="text-mute">
        → {route.profile} {route.dir || 'default'}
      </span>
    </div>
  )
}

const Head = ({ children }: { children: ReactNode }) => (
  <h3 className={clsx(EDGE, 'px-3 py-1.5 text-12 font-semibold tracking-wide text-mute uppercase')}>{children}</h3>
)

// The name over the settings of a feature.
export const SettingsHead = ({ children }: { children: string }) => (
  <h2 className="px-3 py-2 text-12 font-semibold tracking-wide text-mute uppercase">{children}</h2>
)

// The key an address names, drawn unfolded with the anchor as its id.
export type SettingAnchor = { key?: string; anchor: string }

type FeatureSettingsProps = {
  b: Board
  name: string
  config: ConfigRead
  anchor?: string
  editing?: SettingEditing
  reload?: () => Promise<ConfigView>
}

// The settings of one feature by its name, while the config is read and when it cannot be.
export function FeatureSettings({ b, name, config, anchor = '', editing, reload }: FeatureSettingsProps) {
  const { view, err } = config
  if (!view)
    return err ? <Failed reload={() => void config.reload().catch(() => undefined)}>{err}</Failed> : <Skeleton />
  const group = settingGroups(view).find(g => g.feature === name)
  if (!group) return <Empty compact>No settings.</Empty>
  const at = anchorKey(view.sections, anchor)
  return (
    <SettingRows
      b={b}
      group={group}
      total={group.keys.length}
      at={at?.section === name ? { key: at.key, anchor } : undefined}
      hash={view.hash}
      reload={reload ?? config.reload}
      editing={editing}
    />
  )
}

type RowsProps = Edits & {
  b: Board
  group: SettingGroup
  total: number // of the feature's keys before any filter
  at?: SettingAnchor
  flat?: boolean // the rows of a search: no heads, nothing folded
}

// The settings of one feature: its switches, links, granted capabilities, keys and profiles.
export function SettingRows({ b, group: g, total, at, flat, ...edits }: RowsProps) {
  const { editing } = edits
  const set = g.keys.filter(r => r.set).length
  const head = (text: string) => !flat && <Head>{text}</Head>
  return (
    <div data-setting-group={g.feature} className="min-w-0 first:[&>:first-child]:border-t-0">
      {(g.theme || g.switches.length > 0) && head('Switches')}
      {g.theme && <ThemeLine editing={editing} />}
      {g.switches.map(s => (
        <SwitchLine key={s.key} b={b} row={s} editing={editing} />
      ))}
      {g.links.length > 0 && head('Links')}
      {g.links.map(l => (
        <LinkLine key={l.key} link={l} editing={editing} />
      ))}
      {g.grants.length > 0 && head('Granted capabilities')}
      {g.grants.map(c => (
        <GrantLine key={c.capability} grant={c} />
      ))}
      {total > 0 && head(`config.yml · ${keysText(total)}${set ? ` · ${set} set` : ''}`)}
      {foldEntries(g.keys, flat ? 0 : total).map(fold => {
        const hit = fold.rows.find(r => hitOf(r, at))
        const key = (fold.entry ?? fold.rows[0].key) + (hit ? '#' + hit.key : '')
        if (fold.entry) return <EntryFold key={key} feature={g.feature} fold={fold} at={at} {...edits} />
        const [row] = fold.rows
        return <KeyLine key={key} feature={g.feature} row={row} anchor={hitOf(row, at)} {...edits} />
      })}
      {g.routes.length > 0 && head('Profiles by session')}
      {g.routes.map(r => (
        <RouteLine key={r.sessions} route={r} />
      ))}
    </div>
  )
}
