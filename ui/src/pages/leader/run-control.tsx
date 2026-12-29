import clsx from 'clsx'
import { Infinity as AutoIcon, Play, Square } from 'lucide-react'
import { AnimatePresence, motion } from 'motion/react'
import { createContext, useContext, useEffect, useEffectEvent, useRef, useState } from 'react'

import { run as send } from '../../lib/api'
import { useBefore } from '../../lib/before'
import { tipped, useControlTip } from '../../lib/controls'
import { useAvailable } from '../../lib/store'
import { Cmd, useArm } from '../../ui/cmd'
import { HaltCap, recordKey } from '../../ui/desk'
import { SwitchButton } from '../../ui/switch'

// The control's width in px: the Stop or Start segment and the Auto one, the same on every lane.
export const RUN_SLOT = 112

type RunCmd = 'item-start' | 'item-stop' | 'item-auto'

const SEGMENT = '!h-full !rounded-none !border-0 !bg-transparent hover:!bg-hover'

// An issue's, review's or task's run as one segmented control: Stop while it runs, Start while it is held, and an Auto
// segment that is on while the intake decides; off keeps the item as it is.
export function RunControl({
  target,
  run,
  held,
  align,
  shown,
  blocked,
  issue,
  confirm,
}: {
  target: number | string
  run?: string
  held: boolean
  align?: Align
  shown?: boolean
  blocked?: string // why a Start would not work: Start stays inactive and says it
  issue?: boolean // an issue's: the titles add the `run` control's tip
  confirm?: string // Stop asks for a second press with it
}) {
  const before = useBefore()
  const runTip = useControlTip('item-start')
  const own = { target, run, held, blocked, confirm, tip: issue ? runTip : undefined }
  if (!before) return <RunToggle {...own} align={align} shown={shown} />
  return <RunSegments {...own} />
}

type Align = 'left' | 'right' // which edge of the toggle the opened pair hangs from

// Set by a row that knows where its toggle stands; it beats the `align` prop.
export const RunAlign = createContext<Align | undefined>(undefined)

const modeOf = (auto: boolean, held: boolean) => {
  if (auto) return 'auto'
  return held ? 'stopped' : 'started'
}

const faceOf = (auto: boolean, held: boolean) => {
  if (held) return 'border-line text-mute'
  return auto ? 'border-accent/40 text-accent' : 'border-line text-fg'
}

const OFF = 'cursor-default text-faint hover:bg-transparent'

const autoFace = (auto: boolean, ok: boolean) => {
  if (!ok) return OFF
  return auto ? 'bg-accent/15 text-accent' : 'text-mute'
}

// One 24px icon before the track: ■ while it runs, ▶ while it is held. A click opens, over the track and without moving
// it, the pair Stop or Start and Auto (∞, the intake decides); a click outside or Esc folds it.
export function RunToggle({
  target,
  run,
  held,
  align = 'left',
  shown,
  blocked,
  tip,
  confirm,
}: {
  target: number | string
  run?: string
  held: boolean
  align?: Align
  shown?: boolean // opens at mount, without taking the focus: the UI kit's open state
  blocked?: string
  tip?: string
  confirm?: string
}) {
  const [open, setOpen] = useState(!!shown)
  const side = useContext(RunAlign) ?? align
  const can = useAvailable()
  const startOff = can.reason ?? blocked
  const halt = useContext(HaltCap)
  const cap = !held && halt && recordKey(halt)
  const auto = !run
  const mode = modeOf(auto, held) + (blocked ? ' · ' + blocked : '')
  const pick = (cmd: RunCmd) => {
    if (!can.ok) return
    setOpen(false)
    void send(cmd, { item: target })
  }
  const square = useRef<HTMLButtonElement>(null)
  const arm = useArm(confirm, undefined, square)
  const armed = arm.armed && !held && can.ok
  const disarm = useEffectEvent(arm.disarm)
  useEffect(() => disarm(), [target, held, open])
  const stop = () => {
    if (!can.ok) return
    if (arm.needs) return arm.arm()
    arm.disarm()
    pick('item-stop')
  }
  const armedProps = armed ? { 'data-armed': 'fail', title: confirm, 'aria-label': 'Confirm: ' + confirm } : undefined
  const btn =
    'inline-flex size-6 flex-none cursor-pointer items-center justify-center rounded-md outline-none hover:bg-hover focus-visible:ring-2 focus-visible:ring-accent/60'
  // A desk's record shows the pair at once, its key outside: `x` only picks ■.
  if (halt) {
    const off = can.reason ?? (held ? startOff : undefined)
    return (
      <span role="group" aria-label={`Run · ${mode}`} className="flex h-6 items-center gap-1">
        {cap}
        <span className="flex gap-0.5 rounded-lg border border-line bg-panel p-px">
          <button
            type="button"
            aria-pressed={auto}
            aria-disabled={!can.ok}
            title={tipped(
              can.reason ?? (auto ? 'Auto · the intake decides (on)' : 'Auto · hand it to the intake'),
              tip,
            )}
            className={clsx(btn, autoFace(auto, can.ok))}
            onClick={() => pick('item-auto')}
          >
            <AutoIcon className="size-3.5" />
          </button>
          <button
            ref={square}
            type="button"
            data-run-stop={held ? undefined : ''}
            aria-disabled={!!off}
            title={tipped(
              off ??
                (held ? 'Start · patrol leads it on step by step' : 'Stop · the running step ends, no new one starts'),
              tip,
            )}
            className={clsx(btn, off ? OFF : 'text-fg', armed && 'armed t-fail')}
            {...armedProps}
            onClick={() => {
              if (off) return
              if (held) pick('item-start')
              else stop()
            }}
          >
            {held ? <Play className="size-3" /> : <Square className="size-2.5" />}
          </button>
        </span>
      </span>
    )
  }
  return (
    <span
      role="presentation"
      className={clsx('relative flex phone:size-11', cap ? 'h-6' : 'size-6')}
      // WebKit does not focus a clicked button: without this a press blurs the pair and folds it before the click
      onMouseDown={e => e.preventDefault()}
      onBlur={e => {
        if (!e.currentTarget.contains(e.relatedTarget)) setOpen(false)
      }}
      onKeyDown={e => {
        if (e.key !== 'Escape' || !open) return
        e.preventDefault()
        setOpen(false)
      }}
    >
      <button
        type="button"
        title={tipped(can.reason ?? `Run · ${mode}`, tip)}
        aria-label={`Run · ${mode}`}
        aria-expanded={open}
        aria-disabled={!can.ok || undefined}
        onClick={() => {
          if (can.ok || open) setOpen(!open)
        }}
        className={clsx(
          btn,
          'border',
          !!cap && '!w-auto gap-1 px-1',
          can.ok ? faceOf(auto, held) : ['border-line', OFF],
        )}
      >
        {cap}
        {held ? <Play className="size-3" /> : <Square className="size-2.5" />}
      </button>
      <AnimatePresence>
        {open && (
          <motion.span
            initial={{ opacity: 0, scaleX: 0.6 }}
            animate={{ opacity: 1, scaleX: 1 }}
            exit={{ opacity: 0, scaleX: 0.6 }}
            transition={{ duration: 0.14, ease: 'easeOut' }}
            style={{ originX: side === 'right' ? 1 : 0 }}
            className={clsx(
              'absolute top-0 z-20 flex gap-0.5 rounded-lg border border-line bg-panel p-px shadow-lg shadow-black/30',
              side === 'right' ? 'right-0 flex-row-reverse' : 'left-0',
            )}
          >
            {held ? (
              <button
                type="button"
                autoFocus={!shown}
                disabled={!!startOff}
                aria-disabled={!!startOff}
                title={tipped(startOff ?? 'Start · patrol leads it on step by step', tip)}
                className={clsx(btn, startOff ? OFF : 'text-fg')}
                onClick={() => {
                  if (!blocked) pick('item-start')
                }}
              >
                <Play className="size-3" />
              </button>
            ) : (
              <button
                ref={square}
                type="button"
                autoFocus={!shown}
                aria-disabled={!can.ok}
                title={tipped(can.reason ?? 'Stop · the running step ends, no new one starts', tip)}
                className={clsx(btn, can.ok ? 'text-fg' : OFF, armed && 'armed t-fail')}
                {...armedProps}
                onClick={stop}
              >
                <Square className="size-2.5" />
              </button>
            )}
            <button
              type="button"
              autoFocus={!shown && held && !!startOff}
              aria-pressed={auto}
              aria-disabled={!can.ok}
              title={tipped(
                can.reason ?? (auto ? 'Auto · the intake decides (on)' : 'Auto · hand it to the intake'),
                tip,
              )}
              className={clsx(btn, autoFace(auto, can.ok))}
              onClick={() => pick('item-auto')}
            >
              <AutoIcon className="size-3.5" />
            </button>
          </motion.span>
        )}
      </AnimatePresence>
    </span>
  )
}

function RunSegments({
  target,
  run,
  held,
  blocked,
  tip,
  confirm,
}: {
  target: number | string
  run?: string
  held: boolean
  blocked?: string
  tip?: string
  confirm?: string
}) {
  const [busy, setBusy] = useState(false)
  const can = useAvailable()
  const halt = useContext(HaltCap)
  const cap = halt && recordKey(halt)
  const auto = !run
  const pin = held ? 'item-stop' : 'item-start'
  const pick = async (cmd: RunCmd) => {
    if (!can.ok) return
    setBusy(true)
    await send(cmd, { item: target })
    setBusy(false)
  }
  return (
    <span
      role="group"
      aria-label="Run"
      className="inline-flex h-7 flex-none divide-x divide-line overflow-hidden rounded-lg border border-line bg-panel"
      style={{ width: cap ? RUN_SLOT + 24 : RUN_SLOT }}
    >
      {held ? (
        <Cmd
          key="start"
          cmd="item-start"
          args={{ item: target }}
          icon={<Play className="size-3" />}
          label="Start"
          inert={!!blocked}
          title={tipped(blocked ?? 'Start · patrol leads it on step by step', tip)}
          className={clsx(SEGMENT, 'min-w-0 flex-1 justify-center !px-1.5')}
        />
      ) : (
        <Cmd
          key="stop"
          cmd="item-stop"
          args={{ item: target }}
          confirm={confirm}
          icon={
            <>
              {cap}
              <Square className="size-2.5" />
            </>
          }
          label="Stop"
          title={tipped('Stop · the running step ends, no new one starts', tip)}
          className={clsx(SEGMENT, 'min-w-0 flex-1 justify-center !px-1.5')}
        />
      )}
      <SwitchButton
        on={auto}
        disabled={busy}
        aria-disabled={!can.ok}
        title={tipped(
          can.reason ??
            (auto
              ? 'Auto · the intake decides; turn off to keep it as it is'
              : 'Manual · turn on to hand it to the intake'),
          tip,
        )}
        onClick={() => void pick(auto ? pin : 'item-auto')}
        className={clsx(
          'w-[46px] flex-none cursor-pointer text-12 outline-none focus-visible:ring-2 focus-visible:ring-accent/60 focus-visible:ring-inset disabled:cursor-default disabled:opacity-40',
          auto ? 'bg-accent/15 font-medium text-accent' : 'text-mute hover:bg-hover hover:text-fg',
          !can.ok && '!cursor-default !bg-transparent !text-faint',
        )}
      >
        Auto
      </SwitchButton>
    </span>
  )
}
