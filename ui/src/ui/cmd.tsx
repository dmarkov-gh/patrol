import type { ReactNode, RefObject } from 'react'

import clsx from 'clsx'
import { Check, ExternalLink, Loader2, X } from 'lucide-react'
import { createContext, useContext, useEffect, useEffectEvent, useRef, useState } from 'react'

import { PAGE_COMMANDS, type CommandArgs, type CommandName } from '../api/manifest'
import { phoneWhy, run, runNamed } from '../lib/api'
import { fixtureState } from '../fixtures/fixture'
import { usePanel } from '../lib/route'
import { markFiring, useAvailable, useBoard, useFiredByOthers, type StartScope } from '../lib/store'

import type { Tone } from '../lib/types'

const ARM_MS = 5000
const OK_MS = 2000
const FAIL_MS = 3000
const GRACE_MS = 1500
const FLASH_MS = 5000

// True for ms after `value` changes, never at mount.
export function useFlash(value: unknown, ms = FLASH_MS) {
  const prev = useRef(value)
  const [on, setOn] = useState(false)
  useEffect(() => {
    if (Object.is(prev.current, value)) return
    prev.current = value
    setOn(true)
    const t = setTimeout(() => setOn(false), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return on
}

// '' is a button whose onPress sends instead of a command.
export type CmdName = CommandName | ''
export type ArgsOf<C extends CmdName> = C extends CommandName ? CommandArgs[C] : undefined

const isCommand = (cmd: string): cmd is CommandName => Object.hasOwn(PAGE_COMMANDS, cmd)

// A command patrol sent as data is a call once its name is a page command; the server checks its args.
const isCall = (c: { cmd: string; args?: object }): c is CommandCall => isCommand(c.cmd)

export function asCall(cmd: string | undefined, args?: object): CommandCall | undefined {
  const c = { cmd: cmd ?? '', args }
  return isCall(c) ? c : undefined
}

// Picks one equal to v from values, as their type; undefined when none is.
export const oneOf = <T extends string>(values: readonly T[], v: string): T | undefined => values.find(x => x === v)

const runCall = <C extends CommandName>(c: { cmd: C; args?: CommandArgs[C] }) => run(c.cmd, c.args)

// The first rendered word of a command's args: its first declared field's value, '' when unset.
function firstWord(cmd: string, args?: object): string {
  const fields: readonly { name: string }[] = isCommand(cmd) ? PAGE_COMMANDS[cmd] : []
  const name = fields.at(0)?.name
  const v: unknown = name && args ? Object.entries(args).find(([k]) => k === name)?.[1] : undefined
  const first: unknown = Array.isArray(v) ? v.at(0) : v
  return typeof first === 'string' || typeof first === 'number' ? String(first) : ''
}

// An MR URL as repo!n, any other target as is.
export function shortTarget(key: string): string {
  const m = key.match(/^(.*?)\/-\/merge_requests\/(.*)$/)
  return m ? m[1].slice(m[1].lastIndexOf('/') + 1) + '!' + m[2] : key
}

// patrol's actionKey as CommandRow.target; null when the command has no row on the board.
export const boardTarget = <C extends CmdName>(cmd: C, args?: ArgsOf<C>): string | null => targetOf(cmd, args)

function targetOf(cmd: string, args?: object): string | null {
  if (['dismiss', 'browse', 'bridge', 'lookout', 'show', 'panel', 'review-page', 'focus'].includes(cmd)) return null
  if (['chat', 'refresh', 'copy', 'plugins', 'db', 'cleanup'].includes(cmd)) return ''
  return shortTarget(firstWord(cmd, args))
}

type Phase = 'idle' | 'send' | 'wait' | 'ok' | 'fail'

// Blocks from the click until the board shows the command done (or `busy` ends), then ok/fail for a moment.
// A command with no board row settles when the POST returns; track=false skips the board match for shared keys.
export const useAction = <C extends CmdName>(cmd: C, args?: ArgsOf<C>, opts?: ActionOpts) => useSend(cmd, args, opts)

type ActionOpts = { busy?: boolean; track?: boolean }

function useSend(cmd: string, args?: object, opts: ActionOpts = {}) {
  const board = useBoard()
  const target = targetOf(cmd, args)
  const entry =
    opts.track === false || target === null
      ? undefined
      : board?.commands?.find(c => c.cmd === cmd && (c.target ?? '') === target)
  const key = cmd + ' ' + JSON.stringify(args ?? {})
  const flying = entry?.state === 'queued' || entry?.state === 'running' || !!opts.busy
  const [phase, setPhase] = useState<Phase>('idle')
  const marked = useRef<string>(undefined) // the key this hook holds in `firing`
  const others = useFiredByOthers(key, () => marked.current === key)
  const seen = useRef(false)
  const from = useRef<number>(undefined)
  const sending = useRef(false)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const mark = (on: boolean) => {
    const held = marked.current
    if ((held !== undefined) === on) return
    marked.current = on ? key : undefined
    markFiring(held ?? key, on)
  }
  const release = useEffectEvent(() => {
    const held = marked.current
    if (held === undefined) return
    marked.current = undefined
    setTimeout(() => markFiring(held, false), GRACE_MS)
  })
  useEffect(
    () => () => {
      clearTimeout(timer.current)
      release()
    },
    [],
  )

  const settle = (p: 'ok' | 'fail') => {
    mark(false)
    setPhase(p)
    clearTimeout(timer.current)
    timer.current = setTimeout(() => setPhase('idle'), p === 'ok' ? OK_MS : FAIL_MS)
  }
  const onVerdict = useEffectEvent((failed: boolean) => settle(failed ? 'fail' : 'ok'))
  const state = entry?.state
  const at = entry?.ts

  useEffect(() => {
    if (phase !== 'wait') return
    if (flying) {
      seen.current = true
      return
    }
    const failed = state === 'failed' && (seen.current || at !== from.current)
    if (seen.current) return onVerdict(failed)
    const t = setTimeout(() => onVerdict(failed), GRACE_MS)
    return () => clearTimeout(t)
  }, [phase, flying, state, at])

  const available = useAvailable().ok
  const fire = async () => {
    if (sending.current || !available) return false
    sending.current = true
    seen.current = false
    from.current = entry?.ts
    clearTimeout(timer.current)
    mark(true)
    setPhase('send')
    const call = asCall(cmd, args)
    const ok = cmd !== '' && (await (call ? runCall(call) : runNamed(cmd, args)))
    sending.current = false
    if (!ok) settle('fail')
    else if (target === null) {
      mark(false)
      setPhase('idle')
    } else setPhase('wait')
    return ok
  }

  return { phase, busy: phase === 'send' || phase === 'wait' || flying || others, fire }
}

// A second click within ARM_MS confirms a command that asks for one.
// The fixture's ?state=armed shows every confirm armed; a click still arms first.
// A press outside `within` disarms it, and so does a `disarm` event sent to it.
export function useArm(confirm?: string, forced?: boolean, within?: RefObject<HTMLElement | null>) {
  const [armed, setArmed] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  useEffect(() => () => clearTimeout(timer.current), [])
  useEffect(() => {
    if (!armed || !within) return
    const away = (e: PointerEvent) => {
      if (!(e.target instanceof Node) || !within.current?.contains(e.target)) setArmed(false)
    }
    const drop = (e: Event) => {
      e.preventDefault()
      setArmed(false)
    }
    const el = within.current
    el?.addEventListener('disarm', drop)
    document.addEventListener('pointerdown', away)
    return () => {
      el?.removeEventListener('disarm', drop)
      document.removeEventListener('pointerdown', away)
    }
  }, [armed, within])
  const arm = () => {
    setArmed(true)
    clearTimeout(timer.current)
    timer.current = setTimeout(() => setArmed(false), ARM_MS)
  }
  const show = armed || (!!confirm && (!!forced || fixtureState() === 'armed'))
  return { armed: show, needs: !!confirm && !armed, arm, disarm: () => setArmed(false) }
}

// The tone of an armed control: its own, else `you` when `safe`, else `fail`.
export const armedTone = (tone?: Tone, safe?: boolean): Tone => tone ?? (safe ? 'you' : 'fail')

const ARMED_TONES: readonly Tone[] = ['work', 'you', 'fail', 'done', 'claude', 'team', 'idle', 'accent']

// The tone a drawn control is armed in, `fail` for an unknown one; undefined while it is not armed.
export const armedToneOf = (el: HTMLElement): Tone | undefined =>
  el.dataset.armed === undefined ? undefined : (oneOf(ARMED_TONES, el.dataset.armed) ?? 'fail')

// Disarms every drawn armed button under `root`; true when one took it.
export function disarmDrawn(root: ParentNode = document) {
  let took = false
  for (const el of root.querySelectorAll('[data-armed]'))
    if (!el.dispatchEvent(new Event('disarm', { cancelable: true }))) took = true
  return took
}

// One page command with its typed args; over every name it is the union a list of buttons or items holds.
export type CommandCall<C extends CmdName = CommandName> = C extends CmdName ? { cmd: C; args?: ArgsOf<C> } : never

export type CmdProps<C extends CmdName = CmdName> = CommandCall<C> & BtnProps

// True on a desk, whose keys press its buttons: an `outward` one asks for a second press, a click's included.
export const OutwardConfirm = createContext(false)

// True on a Bridge sub-page: an `outward` button asks a key for a second press and runs on one mouse click.
export const KeyOutward = createContext(false)

type BtnProps = {
  label?: ReactNode
  cue?: ReactNode // a flex sibling of the label: stays when the label hides
  doneLabel?: ReactNode
  icon?: ReactNode
  tone?: Tone
  confirm?: string
  outward?: string // the confirm of an act that leaves patrol, asked only under OutwardConfirm or KeyOutward
  armed?: boolean // shows the armed look without a click: the UI kit
  safe?: boolean // destroys nothing: untoned, it arms in `you`, at rest unchanged
  title?: string
  ariaLabel?: string
  solid?: boolean
  outline?: boolean
  size?: 'sm' | 'md'
  disabled?: boolean
  inert?: boolean
  start?: StartScope // a start: inert, the reason as its title, while useAvailable says no
  describedBy?: string
  busy?: boolean
  track?: boolean
  className?: string
  onDone?: (ok: boolean) => void
  onArm?: (on: boolean) => void
  onPress?: () => void // runs instead of the command
  local?: boolean // an onPress that sends no page action: stays active while patrol is unreachable and on a phone
}

const TINT = 'chip-t border border-[color-mix(in_srgb,var(--t)_40%,transparent)]'

function effTone(phase: Phase, tone?: Tone): Tone | undefined {
  if (phase === 'ok') return 'done'
  if (phase === 'fail') return 'fail'
  return tone
}

function cursorOf(off: boolean, busy: boolean) {
  if (!off) return 'cursor-pointer active:scale-[.97]'
  return busy ? 'cursor-progress' : 'cursor-not-allowed'
}

function plainText(inert: boolean, tone?: Tone) {
  if (inert) return 'text-mute'
  return tone ? 'tone' : 'text-fg'
}

type Look = { armed: boolean; result: boolean; solid?: boolean; outline?: boolean; filled?: boolean; off: boolean }

function lookOf({ armed, result, solid, outline, filled, off }: Look, inert: boolean, tone?: Tone) {
  if (armed)
    return clsx(
      !solid && 'border border-transparent',
      'bg-[var(--t)] text-[var(--on-t)] shadow-[0_0_0_2px_var(--panel),0_0_0_4px_var(--t)]',
    )
  if (result) return solid ? 'chip-t ring-t' : TINT
  if (outline && !inert) return TINT
  if (filled)
    return clsx(
      'bg-[var(--t,var(--accent))] text-[var(--on-t,var(--on-accent))] shadow-sm',
      !off && 'hover:brightness-110',
    )
  return clsx('border border-line bg-panel', plainText(inert, tone), !off && 'hover:bg-hover')
}

function Glyph({ phase, busy, icon }: { phase: Phase; busy: boolean; icon?: ReactNode }) {
  if (busy) return <Loader2 className="size-3.5 animate-spin" />
  if (phase === 'ok') return <Check className="size-3.5" />
  if (phase === 'fail') return <X className="size-3.5" />
  return icon
}

export const Cmd = <C extends CmdName>(p: CmdProps<C>) => <Btn {...p} />

// A command patrol sent as data, a local feature's included; inert while `off` says why it may not run.
export function ServerCmd({ off, title, ...p }: BtnProps & { cmd: string; args?: object; off?: string }) {
  return <Btn {...p} inert={!!off} title={off || title} />
}

function Btn({
  cmd,
  args,
  label,
  cue,
  doneLabel,
  icon,
  tone,
  confirm: ownConfirm,
  outward,
  armed: armedProp,
  safe,
  title,
  ariaLabel,
  solid,
  outline,
  size = 'sm',
  disabled,
  inert: inertProp,
  start,
  describedBy,
  busy,
  track,
  className,
  onDone,
  onArm,
  onPress,
  local,
}: BtnProps & { cmd: string; args?: object }) {
  const avail = useAvailable(start)
  const can: { ok: boolean; reason?: string } = local && onPress && !start ? { ok: true } : avail
  const phone = local ? undefined : phoneWhy(cmd)
  const inert = !!inertProp || !can.ok || !!phone
  if (!can.ok) title = can.reason
  // A button inert by its own prop keeps its own reason, such as the Mac's for pairing.
  if (phone && !inertProp) title = phone
  const btn = useRef<HTMLButtonElement>(null)
  const twice = useContext(OutwardConfirm)
  const byKey = useContext(KeyOutward)
  const always = ownConfirm ?? (twice ? outward : undefined)
  const confirm = always ?? (byKey ? outward : undefined)
  const keyOnly = !always && !!confirm
  const { armed: armedNow, needs, arm, disarm } = useArm(confirm, armedProp, btn)
  const armed = armedNow && !inert
  const report = useEffectEvent((on: boolean) => onArm?.(on))
  useEffect(() => {
    report(armed)
    return () => report(false)
  }, [armed])
  const a = useSend(cmd, args, { busy, track })
  const reset = useEffectEvent(disarm)
  const argsKey = JSON.stringify(args ?? {})
  useEffect(() => reset(), [argsKey])
  const off = !!(inert || disabled || a.busy)
  const result = a.phase === 'ok' || a.phase === 'fail'
  const filled = solid && !inert
  const striped = !usePanel() && armed
  const armTone = armedTone(tone, solid || safe)
  const eff = armed ? armTone : effTone(a.phase, tone)
  const shown = a.phase === 'ok' && doneLabel != null ? doneLabel : label
  // With no icon to swap, the busy and result glyphs lie over the hidden label, so the box keeps its size.
  const over = !icon && label != null && (a.busy || (result && shown === label))
  const text = (
    <>
      {shown}
      {cue}
    </>
  )
  return (
    <button
      ref={btn}
      type="button"
      title={armed ? confirm : title}
      aria-label={armed ? 'Confirm: ' + confirm : (ariaLabel ?? (label == null ? title : undefined))}
      aria-disabled={off || undefined}
      aria-busy={(a.busy && !inert && !disabled) || undefined}
      data-page-act
      data-outward={ownConfirm ? undefined : outward}
      data-arm-tone={!ownConfirm && outward ? armTone : undefined}
      data-armed={armed ? armTone : undefined}
      data-main-act={(always && tone !== 'fail') || undefined}
      aria-describedby={describedBy}
      className={clsx(
        'relative inline-flex items-center gap-1.5 rounded-lg font-medium whitespace-nowrap transition-all select-none',
        cursorOf(off, a.busy),
        className,
        disabled && 'opacity-60',
        size === 'sm' ? 'h-7 px-2.5 text-12' : 'h-8 px-3 text-body',
        eff && 't-' + eff,
        lookOf({ armed, result, solid, outline, filled, off }, inert, tone),
        striped && 'armed',
      )}
      onBlur={keyOnly ? disarm : undefined}
      onClick={e => {
        e.stopPropagation()
        if (off) return
        // A key's click has the detail 0.
        if (needs && !(keyOnly && e.detail > 0)) return arm()
        disarm()
        if (onPress) return onPress()
        void a.fire().then(ok => onDone?.(ok))
      }}
    >
      {over ? (
        <>
          <span className="absolute inset-0 flex items-center justify-center">
            <Glyph phase={a.phase} busy={a.busy} />
          </span>
          <span className="inline-flex max-w-full min-w-0 items-center gap-1.5 opacity-0">{text}</span>
        </>
      ) : (
        <>
          <Glyph phase={a.phase} busy={a.busy} icon={icon} />
          {text}
        </>
      )}
      {inert && label != null && title && <span className="sr-only"> ({title})</span>}
    </button>
  )
}

// An external link is an explicit button: a row's title is text, so a tap on the row never leaves the page.
export function OpenBtn({ href, title = 'Open', className }: { href: string; title?: string; className?: string }) {
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      title={title}
      aria-label={title}
      data-page-act
      onClick={e => e.stopPropagation()}
      className={clsx(
        'inline-flex size-7 flex-none items-center justify-center rounded-lg text-mute transition-colors hover:bg-hover hover:text-fg',
        className,
      )}
    >
      <ExternalLink className="size-3.5" />
    </a>
  )
}
