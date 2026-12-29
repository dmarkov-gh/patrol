import type { ReactNode } from 'react'

import { useState } from 'react'

import { DeskGroups, DeskShell, viewRows, type DeskItem } from '../app/desk-shell'
import { useDesk } from '../app/use-desk'
import { AskPort, type AskChoice } from '../pages/task/planner-ask'

import type { Tone } from '../lib/types'

const VIEWS = ['open', 'closed'] as const
export const PREFIX = 'desk:notes:'

const row = (ref: string): DeskItem => ({
  key: 'note:' + ref,
  kind: 'note',
  of: ref,
  ref,
  title: 'Note ' + ref,
  state: '',
  tone: 'idle',
  yours: false,
})
const rowsIn = (...refs: string[]) => viewRows([{ id: 'notes', title: 'Notes', rows: refs.map(row) }])
const ROWS = { open: rowsIn('N1', 'N2'), closed: rowsIn('N3', 'N4') }

export type NotesProps = {
  onRead: (ref: string) => void
  choices?: AskChoice[]
  wordless?: boolean
  find?: string
  yours?: string[] // the refs that wait
  outward?: () => void // a button Enter arms, in place of a question
  confirm?: string // of Read
  record?: ReactNode
  onStop?: () => void
  stopCmd?: 'item-stop' // of Stop
  onFind?: () => boolean
  groups?: string[][] // the refs of each group, in place of the one of each view
  done?: string[] // the refs of a second grouping of `open`
  landOf?: (anchor: string) => undefined
  health?: boolean
  onComment?: () => void // an act of the row beside Read
  tone?: Tone // of Read
  press?: string // the button the offer names
}

export function NotesDesk(props: NotesProps) {
  const { onRead, choices, wordless, find = '', yours = [], outward, confirm, record, onStop, groups } = props
  const [q, setQ] = useState(find)
  const rowsOf = (v: (typeof VIEWS)[number]) =>
    (groups?.flat().map(row) ?? ROWS[v].groups.flatMap(g => g.rows))
      .filter(r => r.ref.includes(q))
      .map(r => ({ ...r, yours: yours.includes(r.ref) }))
  const viewOf = (v: (typeof VIEWS)[number]) => {
    const rows = rowsOf(v)
    if (!groups) return viewRows([{ id: 'notes', title: 'Notes', rows }])
    return viewRows(
      groups.map((g, n) => ({
        id: `${v}${n}`,
        title: `G${n}`,
        empty: 'None',
        rows: rows.filter(r => g.includes(r.ref)),
      })),
    )
  }
  const [shut, setShut] = useState(false)
  const second = viewRows([{ id: 'done', title: 'Done', rows: (props.done ?? []).map(row) }])
  const first = viewOf('open')
  let open = first
  if (props.done)
    open = shut
      ? { ...second, mode: 'done', other: { mode: 'open', groups: first.groups } }
      : { ...first, other: { mode: 'done', groups: second.groups } }
  const views = { open, closed: viewOf('closed') }
  const desk = useDesk({
    prefix: PREFIX,
    keys: true,
    views: VIEWS,
    q,
    setQ,
    rowsOf: v => ({ mode: views[v].mode ?? v, rows: views[v].groups.flatMap(g => g.rows) }),
    group: (v, as) => {
      if (v === 'open') setShut(as === 'done')
    },
  })
  const { cur } = desk
  return (
    <DeskShell
      desk={desk}
      keys
      q={q}
      setQ={setQ}
      views={views}
      list={<DeskGroups groups={views[desk.view].groups} q={q} {...desk.picking} />}
      detail={
        <>
          {outward && (
            <div data-ask="7">
              <button type="button" data-main-act onClick={outward}>
                Ship
              </button>
            </div>
          )}
          {cur?.title}
          {record}
          {choices && <AskPort id="7" ask={7} question="Which one?" choices={choices} wordless={wordless} />}
        </>
      }
      offer={choices && { label: 'Answer', ask: '7', sole: true, press: props.press }}
      tabbed
      feeds
      acts={
        cur
          ? [
              { label: 'Read', confirm, tone: props.tone, onSelect: () => onRead(cur.ref) },
              ...(props.onComment ? [{ label: 'Comment', onSelect: props.onComment }] : []),
            ]
          : []
      }
      cmds={{ main: [], labels: ['Read'], stops: ['Stop'], halts: ['Stop'] }}
      asker={() => ({ from: '' })}
      ownKeys={[]}
      ownHints={[]}
      extras={[!!onStop && { label: 'Stop', cmd: props.stopCmd, onSelect: onStop }]}
      commands={[]}
      links={[]}
      landOf={props.landOf ?? (() => undefined)}
      banter={{ page: 'tasks', body: <textarea aria-label="Write" /> }}
      health={props.health ? { standing: 0, body: 'All well' } : undefined}
      filterId="notes-filter"
      onFind={props.onFind}
    />
  )
}
