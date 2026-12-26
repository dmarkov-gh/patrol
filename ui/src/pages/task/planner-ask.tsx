import clsx from 'clsx'
import { Send } from 'lucide-react'
import { createContext, useContext, useEffect, useEffectEvent, useRef, useState } from 'react'
import { createPortal } from 'react-dom'

import { answerTaskAsk } from '../../lib/api'
import { Cmd } from '../../ui/cmd'
import { Composer, type Draft } from '../../ui/composer'
import { useHeld } from '../../ui/held'

import type { PlannerAsk, TaskDetail, Tone } from '../../lib/types'

export const MOVE_ANCHOR = 'task-move'

// `write`: the option needs a text first, so it goes to the field. `off`: why it cannot be chosen now; `loading`: only
// until its data arrives. `textless`: the card's draft does not go with it. `leads`: it answers nothing and opens where
// to choose, under this letter of the desk. `first`: the menu opens on it.
export type AskChoice = {
  key: string
  label: string
  confirm?: string
  tone?: Tone
  safe?: boolean
  write?: boolean
  off?: string
  loading?: boolean
  textless?: boolean
  leads?: string
  first?: boolean
  press: () => void
}

// A drawn ask as another surface answers it, through the card's own submit. `draft` names what the card has typed and
// attached, `blocked` why nothing can be answered now; `write` focuses the card's field.
export type LiveAsk = {
  ask: number // its id: a new question may have the same text
  question: string
  choices: AskChoice[]
  draft?: string
  blocked?: string
  wordless?: boolean // it takes no answer in the user's own words
  write: () => void
}

export type AskBookApi = {
  add: (id: string, read: () => LiveAsk) => () => void
  get: (id: string) => LiveAsk | undefined // not while rendering
}

export function newAskBook(onAdd?: (id: string) => void): AskBookApi {
  const asks = new Map<string, () => LiveAsk>()
  return {
    add: (id, read) => {
      asks.set(id, read)
      onAdd?.(id)
      return () => {
        if (asks.get(id) === read) asks.delete(id)
      }
    },
    get: id => asks.get(id)?.(),
  }
}

export const AskBook = createContext<AskBookApi | null>(null)

export function draftLine(d: Draft): string | undefined {
  const files = d.files.length && `${d.files.length} ${d.files.length === 1 ? 'file' : 'files'}`
  return [d.text, files].filter(Boolean).join(' · ') || undefined
}

// Lists its ask in the book while mounted; it sits in a Composer's `actions`, a wordless one anywhere.
export function AskPort({ id, ...ask }: { id: string } & Omit<LiveAsk, 'write'>) {
  const book = useContext(AskBook)
  const mark = useRef<HTMLSpanElement>(null)
  const read = useEffectEvent((): LiveAsk => ({
    ...ask,
    write: () => mark.current?.parentElement?.parentElement?.querySelector('textarea')?.focus(),
  }))
  useEffect(() => book?.add(id, () => read()), [book, id])
  return <span ref={mark} hidden />
}

// Send for the answer in the user's words: it needs text, and ⌘↵ in the answer box presses it.
function SendText({ d, locked, className, send }: { d: Draft; locked?: string; className?: string; send: () => void }) {
  const mark = useRef<HTMLSpanElement>(null)
  const press = () => {
    if (!locked && d.text) send()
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
        className={className}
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
  sheet,
  early,
  onWrite,
  onAnswered,
}: {
  taskKey: string
  ask: PlannerAsk
  live?: boolean
  locked?: string // why nothing can be answered now: every control is inert with it as title
  sheet?: boolean // the options stand above the box, one per line, sized for a finger
  early?: () => boolean // true while a press must send nothing
  onWrite?: () => void
  onAnswered?: (id: number) => void
}) {
  const [top, setTop] = useState<HTMLElement | null>(null)
  const holdKey = `planner:${ask.id}`
  const hold = useHeld(holdKey)
  const answer = async (option: string, text: string, files: File[]) => {
    if (locked) return false
    const ok = await answerTaskAsk(taskKey, ask.id, option, text, files)
    if (ok) onAnswered?.(ask.id)
    return ok
  }
  const press = (option: string) => hold.send(() => answer(option, '', []))
  const submit = (d: Draft, option: string) => {
    if (!early?.()) d.submit((text, files) => answer(option, text, files))
  }
  const options = (d?: Draft) =>
    ask.options.map(o => (
      <Cmd
        key={o.key}
        cmd=""
        label={<span className={clsx('min-w-0', sheet ? 'text-left break-words' : 'truncate')}>{o.label}</span>}
        title={locked ?? o.label}
        size={onWrite ? 'sm' : 'md'}
        className={
          sheet
            ? '!h-auto min-h-11 w-full min-w-0 py-2 !whitespace-normal'
            : 'max-w-full min-w-0 phone:h-auto phone:py-2'
        }
        busy={hold.held || d?.busy}
        inert={!!locked}
        onPress={() => (d ? submit(d, o.key) : void press(o.key))}
      />
    ))
  if (!onWrite) {
    return (
      <div className={clsx('flex min-w-0 flex-col', sheet ? 'gap-3' : 'gap-2')}>
        {sheet && ask.options.length > 0 && (
          <div ref={setTop} className="flex flex-col gap-2 border-b border-line pb-3" />
        )}
        <Composer
          bare
          draft={`task:${taskKey}:ask:${ask.id}`}
          ask={holdKey}
          label="Answer planner"
          placeholder="in your own words · ⌘↵ sends"
          disabled={locked}
          actions={d => (
            <>
              <AskPort
                id="planner"
                ask={ask.id}
                question={ask.question}
                choices={ask.options.map(o => ({ key: o.key, label: o.label, press: () => submit(d, o.key) }))}
                draft={draftLine(d)}
                blocked={locked ?? (d.busy ? 'Answer sent' : undefined)}
              />
              {sheet ? top && createPortal(options(d), top) : options(d)}
              <SendText
                d={d}
                locked={locked}
                className={sheet ? 'ml-auto !h-11' : undefined}
                send={() => submit(d, '')}
              />
              <span className={clsx('text-meta text-mute', sheet && 'basis-full')}>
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
