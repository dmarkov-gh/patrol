import clsx from 'clsx'
import { Send } from 'lucide-react'
import { Fragment, useState, type ReactNode } from 'react'

import {
  Age,
  answerConfirm,
  Cmd,
  CommandBlock,
  Md,
  Peek,
  RecordLink,
  recordHref,
  useHeld,
  useInsideKeys,
  usePersistent,
  type MessageHref,
} from '../../sdk'

import type { BusBlocks, BusMeta, BusRef, QuestionBlock } from '../../sdk'

const CHIP = 'inline-block max-w-[9rem] truncate rounded-md bg-hover px-1.5 font-mono text-time align-bottom'

const stop = (e: { stopPropagation: () => void }) => e.stopPropagation()
const tokens = (n: number) => (n >= 1000 ? Math.round(n / 1000) + 'k' : String(n))

// A reference as a link to its record; an MR, a commit or a file has no record page and reads as mono text.
function RefChip({ r }: { r: BusRef }) {
  switch (r.kind) {
    case 'item':
      return (
        <a
          href={recordHref('item', r.id)}
          onClick={stop}
          className="relative z-10 font-mono text-meta text-accent hover:underline"
        >
          #{r.id}
        </a>
      )
    case 'task':
    case 'delivery':
      return <RecordLink kind={r.kind} id={r.id} href={recordHref(r.kind, r.id)} bare />
    case 'run':
      return <RecordLink kind="run" id={r.id} href={recordHref('area_run', r.id)} bare />
    case 'mr':
      return <span className="font-mono text-meta text-mute">!{r.id}</span>
    case 'commit':
      return <span className="font-mono text-meta text-mute">{r.id.slice(0, 8)}</span>
    default:
      return <span className="font-mono text-meta text-mute">{r.name || r.id}</span>
  }
}

// One line that never wraps, its text cut from the tail (the branch first); the changed files are one `+N files` chip.
function MetaFooter({ meta, lead, time }: { meta?: BusMeta; lead?: ReactNode; time: boolean }) {
  const files = meta?.files ?? []
  const items: ReactNode[] = [
    lead,
    time && meta?.at ? <Age key="at" epoch={meta.at} /> : undefined,
    meta?.model,
    meta?.tokens ? tokens(meta.tokens) : undefined,
    meta?.minutes ? Math.round(meta.minutes) + 'm' : undefined,
    meta?.branch ? (
      <span key="branch" className="font-mono" title={meta.branch}>
        {meta.branch}
      </span>
    ) : undefined,
  ].filter(Boolean)
  if (!items.length && !files.length) return null
  return (
    <div className="flex min-w-0 items-center gap-1.5 text-meta leading-snug whitespace-nowrap text-mute">
      <span className="min-w-0 flex-1 truncate">
        {items.map((x, n) => (
          <Fragment key={n}>
            {n > 0 && ' · '}
            {x}
          </Fragment>
        ))}
      </span>
      {files.length > 0 && (
        <Peek
          card={
            <ul className="m-0 flex list-none flex-col gap-0.5 p-0 font-mono text-meta break-all">
              {files.map(f => (
                <li key={f}>{f}</li>
              ))}
            </ul>
          }
        >
          <button type="button" onClick={stop} className={clsx(CHIP, 'flex-none cursor-default text-fg')}>
            +{files.length} files
          </button>
        </Peek>
      )}
    </div>
  )
}

// A message body as its blocks, meta as the row footer. `rest` leaves text and question to the row's own title and
// `lead` opens the footer; a body with no blocks shows `fallback`.
export function Blocks({
  blocks,
  fallback,
  rest,
  lead,
  issueLinks,
  messageHref,
  time = true,
  className,
}: {
  blocks?: BusBlocks
  fallback?: string
  rest?: boolean
  time?: boolean // false when the row's head already shows when it was sent
  lead?: ReactNode
  issueLinks?: boolean // `#12` in the text links the issue
  messageHref?: MessageHref // `Q5` in the text links the message
  className?: string
}) {
  const b = blocks ?? {}
  const refs = (b.refs ?? []).filter(r => r.kind !== 'file') // a file ref is the row's attachment list
  const facts = Object.entries(b.facts ?? {})
  const commands = b.commands ?? []
  const any = b.text || b.question || refs.length || facts.length || commands.length || b.meta
  if (!any && !lead)
    return fallback ? (
      <Md breaks issueLinks={issueLinks} messageHref={messageHref} className={className}>
        {fallback}
      </Md>
    ) : null
  return (
    <div className={clsx('flex min-w-0 flex-col gap-1.5', className)}>
      {!rest && b.text && (
        <Md breaks issueLinks={issueLinks} messageHref={messageHref}>
          {b.text.markdown}
        </Md>
      )}
      {!rest && b.question && (
        <div className="min-w-0">
          <Md breaks issueLinks={issueLinks} messageHref={messageHref}>
            {b.question.text}
          </Md>
          {!!b.question.options?.length && (
            <ul className="m-0 mt-0.5 flex list-none flex-col gap-0.5 p-0 text-12h text-mute">
              {b.question.options.map(o => (
                <li key={o.key}>
                  <span className="font-mono">{o.key}</span> {o.label}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
      {refs.length > 0 && (
        <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5">
          {refs.map(r => (
            <RefChip key={r.kind + r.id} r={r} />
          ))}
        </div>
      )}
      {facts.length > 0 && (
        <dl className="m-0 grid grid-cols-[max-content_minmax(0,1fr)] gap-x-3 gap-y-0.5 text-12">
          {facts.map(([k, v]) => (
            <div key={k} className="contents">
              <dt className="font-mono text-mute">{k}</dt>
              <dd className="m-0 min-w-0 break-words">{v}</dd>
            </div>
          ))}
        </dl>
      )}
      {commands.map((c, n) => (
        <CommandBlock key={n} command={c.command} dir={c.dir} />
      ))}
      <MetaFooter meta={b.meta} lead={lead} time={time} />
    </div>
  )
}

// A button per option, and a text field when the question is free or an option is a reply. A reply option, and Send on
// a free question, stay inert until text is typed; a plain option sends its key.
export function QuestionAnswer({
  question,
  send,
  locked,
  ask,
  kind,
}: {
  question: QuestionBlock
  send: (option: string, text: string) => Promise<boolean>
  locked?: string
  ask?: number // the open question's id: an ok answer holds every control until it changes
  kind?: string // the asking item's kind, which picks the options that take a second press
}) {
  const [memory, setMemory] = useState('')
  const [stored, setStored] = usePersistent('draft:question:' + (ask ?? ''), '')
  // Without an ask no key tells one question from another.
  const [text, setText] = ask === undefined ? [memory, setMemory] : [stored, setStored]
  const keys = useInsideKeys()
  const { held, kept, send: hold } = useHeld(ask)
  const typed = text.trim()
  const options = question.options ?? []
  const field = !!question.free || options.some(o => o.action === 'reply')
  const go = (option: string) =>
    hold(
      async () => {
        const ok = await send(option, typed)
        if (ok) setText('')
        return ok
      },
      { text },
    )
  return (
    <div
      role="presentation"
      className="flex min-w-0 flex-col gap-2"
      onClick={stop}
      onPointerDown={stop}
      onPointerMove={stop}
      onPointerUp={stop}
      onKeyDown={keys}
    >
      {options.length > 0 && (
        <div className="flex flex-wrap items-center gap-2">
          {options.map(o => {
            const needs = o.action === 'reply' && !typed
            const confirm = answerConfirm(kind, o.action)
            return (
              <Cmd
                key={o.key}
                cmd=""
                label={<span className="min-w-0 truncate">{o.label}</span>}
                title={locked ?? (needs ? 'Type a text first' : o.label)}
                className="max-w-full min-w-0 phone:h-auto phone:py-2"
                busy={held}
                inert={!!locked || needs}
                confirm={confirm}
                tone={confirm && o.action === 'drop' ? 'fail' : undefined}
                safe={o.action !== 'drop'}
                onPress={() => void go(o.key)}
                local
              />
            )
          })}
        </div>
      )}
      {field && (
        <div className="flex min-w-0 items-center gap-2">
          <input
            value={kept?.text ?? text}
            readOnly={held}
            data-unsent={(!!typed && !held) || undefined}
            onChange={e => setText(e.target.value)}
            onKeyDown={e => {
              if (e.key === 'Enter' && typed && question.free && !locked) void go('')
            }}
            placeholder="Answer in your own words"
            aria-label="Answer"
            className="h-8 min-w-0 flex-1 rounded-lg border border-line bg-raised px-3 text-body outline-none focus:border-accent"
          />
          {question.free && (
            <Cmd
              cmd=""
              label="Send"
              icon={<Send className="size-3.5" />}
              size="md"
              title={locked ?? (typed ? 'Send the answer' : 'Type an answer first')}
              busy={held}
              inert={!!locked || !typed}
              onPress={() => void go('')}
              local
            />
          )}
        </div>
      )}
    </div>
  )
}
