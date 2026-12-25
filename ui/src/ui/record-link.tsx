import type { ReactNode } from 'react'

import clsx from 'clsx'

import { href } from '../lib/route'
import { Age } from './marks'
import { Peek } from './peek'

import type { RecordView } from '../api/web'
import type { Field } from './fields'

const LETTER: Record<string, string> = { delivery: 'D', event: 'E', subscription: 'S', message: 'Q' }

// The id as written on the page: `D12`, `E340`, `S7`, `Q5`, `run 9`, `step 5`, else `kind 3`.
export const recordPrefix = (kind: string, id: number | string) => (LETTER[kind] ? LETTER[kind] + id : `${kind} ${id}`)

// The page of a record: a task its own, any other table the record route, whose owner the page resolves on load.
export const recordHref = (table: string, id: string | number): string =>
  table === 'task' ? href('task', String(id)) : href('patrol', 'record', table, String(id))

const TIME_COLUMN = /^(at|created|updated|started|ended|deadline|due)$|_at$/

// The fields of a record for `Fields`: a reference as a RecordLink, a time column as an age, the rest as its value.
export function recordFields(rec: RecordView): Field[] {
  return rec.fields.map(f => ({
    key: f.name,
    value: f.value,
    ref: f.ref ? { kind: f.ref.table, id: f.ref.id, href: recordHref(f.ref.table, f.ref.id) } : undefined,
    time: f.type === 'INTEGER' && TIME_COLUMN.test(f.name) ? true : undefined,
  }))
}

// A reference to a record: the id in mono, the kind muted before a letter id (a word id names it); `state`, `at` or `deleted` add a Peek card on hover and focus.
export function RecordLink({
  kind,
  id,
  href,
  state,
  at,
  deleted,
  note,
  bare,
  card: custom,
  row,
}: {
  kind: string
  id: number | string
  href?: string
  state?: string
  at?: number
  deleted?: boolean
  note?: string // a muted word after the id
  bare?: boolean // inside prose: no kind label
  card?: ReactNode // the Peek card in place of the state/age one
  row?: boolean // the link j/k focus for its list row
}) {
  const text = recordPrefix(kind, id)
  const mono = 'font-mono'
  const peek = !!state || at !== undefined || !!deleted || !!custom
  const idNode =
    href && !deleted ? (
      <a
        data-list-row={row || undefined}
        href={href}
        onClick={e => e.stopPropagation()}
        className={clsx(mono, 'text-accent hover:underline')}
      >
        {text}
      </a>
    ) : (
      <span
        role={peek ? 'link' : undefined}
        aria-disabled={peek ? true : undefined}
        tabIndex={peek ? 0 : undefined}
        className={clsx(
          mono,
          deleted ? 'text-faint line-through' : 'text-mute',
          peek && 'focus-visible:outline-2 focus-visible:outline-accent',
        )}
      >
        {text}
      </span>
    )
  const body = (
    <span className="relative z-10 inline-flex min-w-0 items-baseline gap-1">
      {!bare && !!LETTER[kind] && (
        <>
          <span className="text-mute">{kind}</span>{' '}
        </>
      )}
      {idNode}
      {note && (
        <>
          {' '}
          <span className="text-mute">· {note}</span>
        </>
      )}
    </span>
  )
  if (!peek) return body
  const card = custom ?? (
    <span className="grid gap-0.5">
      <span>
        <span className="text-mute">{kind}</span> <span className="font-mono">{text}</span>
      </span>
      {deleted && <span className="text-fail">deleted</span>}
      {state && <span className="text-mute">{state}</span>}
      {at !== undefined && <Age epoch={at} className="text-mute" />}
    </span>
  )
  return <Peek card={card}>{body}</Peek>
}
