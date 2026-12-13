import { Send } from 'lucide-react'
import { useEffect, useEffectEvent, useRef } from 'react'

import { answerTaskAsk } from '../../lib/api'
import { Cmd } from '../../ui/cmd'
import { Composer, type Draft } from '../../ui/composer'
import { useHeld } from '../../ui/held'

import type { PlannerAsk, TaskDetail } from '../../lib/types'

export const MOVE_ANCHOR = 'task-move'

// Send for the answer in the user's words: it needs text, and ⌘↵ in the answer box presses it.
function SendText({ d, locked, send }: { d: Draft; locked?: string; send: () => Promise<boolean> }) {
  const mark = useRef<HTMLSpanElement>(null)
  const press = () => {
    if (!locked && d.text) d.submit(send)
  }
  const onKey = useEffectEvent((e: KeyboardEvent) => {
    const box = mark.current?.parentElement?.parentElement
    if (e.key !== 'Enter' || !(e.metaKey || e.ctrlKey) || !(e.target instanceof Node) || !box?.contains(e.target))
      return
    e.preventDefault()
    press()
  })
  useEffect(() => {
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
  return (
    <>
      <span ref={mark} hidden />
      <Cmd
        cmd=""
        label="Send"
        icon={<Send className="size-3.5" />}
        size="md"
        title={locked ?? (d.text ? 'Send the answer to the planner' : 'Add a text or pick an option')}
        busy={d.busy}
        inert={!!locked || !d.text}
        onPress={press}
      />
    </>
  )
}

// The question the planner waits on, if any.
export const openPlannerAsk = (detail: TaskDetail | null | undefined) => detail?.asks?.findLast(a => !a.answered)

// The planner's question as buttons, one per option. `onWrite` (the menu's row) adds Write…, which leaves the free
// text to the task page; without it the answer in the user's own words has its box, with pasted or dropped files, and Send.
export function PlannerQuestion({
  taskKey,
  ask,
  live,
  locked,
  onWrite,
  onAnswered,
}: {
  taskKey: string
  ask: PlannerAsk
  live?: boolean
  locked?: string // why nothing can be answered now: every control is inert with it as title
  onWrite?: () => void
  onAnswered?: (id: number) => void
}) {
  const holdKey = `planner:${ask.id}`
  const hold = useHeld(holdKey)
  const answer = async (option: string, text: string, files: File[]) => {
    if (locked) return false
    const ok = await answerTaskAsk(taskKey, ask.id, option, text, files)
    if (ok) onAnswered?.(ask.id)
    return ok
  }
  const press = (option: string) => hold.send(() => answer(option, '', []))
  const options = (d?: Draft) =>
    ask.options.map(o => (
      <Cmd
        key={o.key}
        cmd=""
        label={<span className="min-w-0 truncate">{o.label}</span>}
        title={locked ?? o.label}
        size={onWrite ? 'sm' : 'md'}
        className="max-w-full min-w-0"
        busy={hold.held || d?.busy}
        inert={!!locked}
        onPress={() => (d ? d.submit((text, files) => answer(o.key, text, files)) : void press(o.key))}
      />
    ))
  if (!onWrite) {
    return (
      <div className="flex min-w-0 flex-col gap-2">
        <Composer
          bare
          draft={`task:${taskKey}:ask:${ask.id}`}
          ask={holdKey}
          label="Answer planner"
          placeholder="in your own words · ⌘↵ sends"
          disabled={locked}
          actions={d => (
            <>
              {options(d)}
              <SendText d={d} locked={locked} send={() => answer('', d.text, d.files)} />
              <span className="text-[11.5px] text-mute">
                {live ? 'Planner is running · it reads the answer at once' : 'Planner starts on your answer'}
              </span>
            </>
          )}
        />
      </div>
    )
  }
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="flex flex-wrap items-center gap-2">
        {options()}
        <Cmd
          cmd=""
          label="Write…"
          title={locked ?? 'Answer in your own words'}
          busy={hold.held}
          inert={!!locked}
          onPress={onWrite}
        />
      </div>
    </div>
  )
}
