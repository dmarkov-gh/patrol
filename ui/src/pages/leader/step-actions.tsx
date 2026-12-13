import clsx from 'clsx'
import { MoreHorizontal, X } from 'lucide-react'
import { useEffect, useRef, useState, type KeyboardEvent } from 'react'

import { actKey, withNote, type StepAct } from '../../lib/cards'
import { controlTip, tipped } from '../../lib/controls'
import { useAvailable, useBoard } from '../../lib/store'
import { asCall, Cmd, useAction, type CmdName, type CommandCall } from '../../ui/cmd'

const lower = (act: StepAct) => act.label.toLowerCase()

// The comment of a step action, then the command that sends it; Enter sends, Esc closes. A required act is inert until a text is typed.
export function StepNote({ act, onClose }: { act: StepAct; onClose: () => void }) {
  const [note, setNote] = useState('')
  const field = useRef<HTMLInputElement>(null)
  const text = note.trim()
  const call: CommandCall<CmdName> = asCall(act.cmd, withNote(act, text)) ?? { cmd: '' }
  const ready = !act.required || !!text
  const { busy, fire } = useAction(call.cmd, call.args)
  const tip = controlTip(useBoard()?.controls, act.cmd)
  useEffect(() => field.current?.focus(), [])
  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Escape') onClose()
    else if (e.key === 'Enter' && ready && !busy && !act.confirm) void fire().then(ok => ok && onClose())
  }
  return (
    <div role="group" aria-label={act.label} className="flex min-w-0 items-center gap-1.5">
      <input
        ref={field}
        value={note}
        onChange={e => setNote(e.target.value)}
        onKeyDown={onKeyDown}
        placeholder={act.required ? `Why ${lower(act)}?` : 'Comment (optional)'}
        aria-label={`${act.required ? 'Reason' : 'Comment'} to ${lower(act)}`}
        className="h-7 min-w-0 flex-1 rounded-lg border border-line bg-bg px-2.5 text-[12.5px] outline-none focus:border-accent/60"
      />
      <Cmd
        {...call}
        label={act.label}
        tone={act.tone}
        confirm={act.confirm}
        inert={!ready}
        title={tipped(ready ? undefined : 'Type a reason first', tip)}
        onDone={ok => ok && onClose()}
      />
      <Cmd
        cmd=""
        icon={<X className="size-3.5" />}
        title="Cancel"
        ariaLabel={`Cancel ${lower(act).split(' ')[0]}`}
        onPress={onClose}
        local
      />
    </div>
  )
}

// A Board row's step actions: a `⋯` that opens, over the row, the list of the acts and then the picked one's comment field.
export function StepMenu({ acts, compact }: { acts: StepAct[]; compact?: boolean }) {
  const [open, setOpen] = useState(false)
  const [act, setAct] = useState<StepAct | null>(null)
  const root = useRef<HTMLSpanElement>(null)
  const controls = useBoard()?.controls
  const can = useAvailable()
  const shown = open && (can.ok || !!act)
  const close = () => {
    setOpen(false)
    setAct(null)
  }
  useEffect(() => {
    if (!open) return
    const away = (e: PointerEvent) => {
      if (e.target instanceof Node && !root.current?.contains(e.target)) {
        setOpen(false)
        setAct(null)
      }
    }
    document.addEventListener('pointerdown', away)
    return () => document.removeEventListener('pointerdown', away)
  }, [open])
  if (!acts.length) return null
  return (
    <span
      ref={root}
      role="presentation"
      className={clsx('relative flex flex-none', compact ? 'size-[18px]' : 'size-7')}
      onKeyDown={e => {
        if (e.key === 'Escape') close()
      }}
    >
      <button
        type="button"
        title={can.reason ?? 'Step actions'}
        aria-label="Step actions"
        aria-expanded={shown}
        aria-disabled={!can.ok || undefined}
        onClick={() => {
          if (!can.ok) return
          setAct(null)
          setOpen(!open)
        }}
        className={clsx(
          'inline-flex cursor-pointer items-center justify-center rounded-lg text-mute outline-none hover:bg-hover hover:text-fg focus-visible:ring-2 focus-visible:ring-accent/60',
          compact ? 'size-[18px]' : 'size-7',
          !can.ok && '!cursor-not-allowed !bg-transparent !text-faint',
        )}
      >
        <MoreHorizontal className={compact ? 'size-3.5' : 'size-4'} />
      </button>
      {shown && (
        <span className="absolute top-full right-0 z-20 mt-1 flex w-72 max-w-[80vw] flex-col gap-0.5 rounded-lg border border-line bg-panel p-1.5 shadow-lg shadow-black/30">
          {act ? (
            <StepNote key={actKey(act)} act={act} onClose={close} />
          ) : (
            acts.map(a => (
              <button
                key={actKey(a)}
                type="button"
                title={controlTip(controls, a.cmd)}
                onClick={() => setAct(a)}
                className="cursor-pointer rounded-md px-2.5 py-1.5 text-left text-[13px] outline-none hover:bg-hover focus-visible:bg-hover"
              >
                {a.label}
              </button>
            ))
          )}
        </span>
      )}
    </span>
  )
}
