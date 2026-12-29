import type { ReactNode } from 'react'

import { useColumnPicks, type Column } from '../ui/columns'
import { Empty } from '../ui/section'
import { dotted, goColumn, Loading, runKey, runName, runRows, runs, stepsOf, Title, turnOf } from './columns-parts'

import type { StepHead } from '../api/tracker'
import type { DeskAct } from '../ui/desk'

const RUNS_REM = 26
const STEP = 'step'

const runsId = (id: string, step: string) => `runs:${id}:${step}`

export const loadingSteps = <Loading label="Loading the steps" />

// The picks of an item's columns and the runs of its steps; `level` is the run the address names in step `inStep`.
export function useRunPicks(
  id: string,
  rowId: string,
  told: string | undefined,
  inStep: string | undefined,
  level: string | undefined,
  trail?: StepHead[],
) {
  const { picks, pick, hold } = useColumnPicks({
    [rowId]: told,
    ...(inStep && { [runsId(id, inStep)]: level && runKey(level) }),
  })
  const steps = stepsOf(trail)
  // The run the address names, else the picked one, the newest until one is.
  const runOf = (name: string) => {
    const all = steps.get(name) ?? []
    if (level) return all.find(s => String(s.id) === level)
    return all.find(s => runKey(s.id) === picks[runsId(id, name)]) ?? all.at(-1)
  }
  // The only run of a step opens with no list.
  const soleOf = (name: string) => {
    const all = steps.get(name) ?? []
    return all.length === 1 && (!level || String(all[0].id) === level) ? all[0] : undefined
  }
  return { picks, pick, hold, steps, runOf, soleOf }
}

type RunColumnsOpts = {
  id: string
  steps: Map<string, StepHead[]>
  soleOf: (name: string) => StepHead | undefined
  hrefOf: (...rest: string[]) => string
  plain: Pick<Column, 'keys' | 'acts' | 'actsOf'>
  pending: boolean
  inStep?: string
  level?: string
  shownRun?: StepHead
  body: (s: StepHead) => ReactNode
}

// The column of one run, and the columns a step's row opens.
export function runColumnsOf(opts: RunColumnsOpts) {
  const { id, steps, soleOf, hrefOf, plain, pending, inStep, level, shownRun, body } = opts
  const runColumn = (all: StepHead[], s: StepHead, to: string): Column => ({
    ...plain,
    id: 'run:' + id,
    name: 'run',
    main: [],
    href: to,
    title: runName(all, s),
    head: <Title meta={dotted([s.step, ...turnOf(s)])}>{runName(all, s)}</Title>,
    body: body(s),
  })
  const runColumns = (name: string): Column[] => {
    const all = steps.get(name) ?? []
    const sole = soleOf(name)
    if (sole) return [runColumn(all, sole, hrefOf(STEP, name, String(sole.id)))]
    const list: Column = {
      ...plain,
      id: runsId(id, name),
      name,
      title: name,
      href: hrefOf(STEP, name),
      rem: RUNS_REM,
      head: <Title meta={runs(all.length)}>{name}</Title>,
      rows: runRows(all, run => hrefOf(STEP, name, run)),
      body: !all.length && (pending ? loadingSteps : <Empty>{`No ${name} step ran.`}</Empty>),
    }
    if (inStep === undefined) return [list]
    const run = {
      ...plain,
      id: 'run:' + id,
      name: 'run',
      main: [],
      href: hrefOf(STEP, name, level ?? String(shownRun?.id)),
    }
    if (shownRun) return [list, runColumn(all, shownRun, run.href)]
    if (!level) return [list]
    const none = pending ? loadingSteps : <Empty>{`No run ${level} of ${name}.`}</Empty>
    return [list, { ...run, title: 'run', body: none }]
  }
  return { runColumn, runColumns }
}

// The chat a button opens hangs from it, so its item goes to the column that draws it, at `home`.
export const atHead =
  (tab: string | undefined, home: string) =>
  (a: DeskAct): DeskAct =>
    a.opens && a.onSelect
      ? {
          ...a,
          onSelect: () => {
            if (tab) goColumn(home)
            a.onSelect?.()
          },
        }
      : a
