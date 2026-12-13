import clsx from 'clsx'
import { useState, type ReactNode } from 'react'

import { usePanel } from '../../lib/route'
import { startUpdate, useBoard, useUpdate } from '../../lib/store'
import { Meta } from '../../rows/parts'
import { Cmd } from '../../ui/cmd'
import { Empty, Section } from '../../ui/section'
import { size } from '../../features/store'
import { PatrolRow, Reason } from './row'

import type { CleanupClass, ResetPlan } from '../../api/web'

const NO_COUNTS = 'Nothing counted yet. The first count comes with the Disk job.'
const LABEL = 'text-[11px] font-semibold tracking-wide text-mute uppercase'
const COUNT_COL = 'w-24 text-right'

const entries = (n: number) => `${n} ${n === 1 ? 'entry' : 'entries'}`
const figures = (n: number, bytes: number) => `${n} · ${size(bytes)}`

const classConfirm = (c: CleanupClass) => `Drops ${entries(c.count)} of ${c.class}, ${size(c.bytes)}. Open work stays.`

const allConfirm = (rows: CleanupClass[]) => {
  const held = rows.filter(c => c.count > 0)
  const bytes = held.reduce((a, c) => a + c.bytes, 0)
  const count = held.reduce((a, c) => a + c.count, 0)
  return `Drops ${entries(count)} in ${held.length} ${held.length === 1 ? 'class' : 'classes'}, ${size(bytes)}. Open work stays.`
}

const NOTHING = 'Nothing to clean'

// The meta of a class row: what it holds, its feature only when the name differs, and on request.
export const metaItems = (c: CleanupClass) => [c.what, c.feature !== c.class && c.feature, c.on_request && 'on request']

function ClassRow({ c }: { c: CleanupClass }) {
  const [armed, setArmed] = useState(false)
  const confirm = classConfirm(c)
  return (
    <PatrolRow
      lead={<span className="w-4 flex-none" aria-hidden />}
      title={c.class}
      titleClass="font-mono"
      right={
        <>
          <span className={clsx(COUNT_COL, 'text-mute tabular-nums')}>
            <span className="text-fg">{figures(c.count, c.bytes)}</span>
          </span>
          <Cmd
            cmd="cleanup"
            args={{ class: c.class }}
            label="Clean"
            confirm={confirm}
            inert={c.count === 0}
            title={c.count === 0 ? NOTHING : `Clean ${c.class}`}
            ariaLabel={`Clean ${c.class}`}
            onArm={setArmed}
          />
        </>
      }
    >
      <div title={metaItems(c).filter(Boolean).join(' · ')}>
        <Meta items={metaItems(c)} className="truncate" />
      </div>
      {armed && <Reason>{confirm}</Reason>}
    </PatrolRow>
  )
}

function CleanupHead() {
  const panel = usePanel()
  return (
    <div className={clsx('flex items-center py-1.5', LABEL, panel ? 'gap-x-2 px-3' : 'gap-x-3 px-4')}>
      <span className={clsx('flex-1', panel ? 'pl-6' : 'pl-7')}>Class</span>
      <span className={COUNT_COL}>Count · size</span>
      <span className="w-14 flex-none" aria-hidden />
    </div>
  )
}

function CleanAll({ rows, onArm }: { rows: CleanupClass[]; onArm: (on: boolean) => void }) {
  const count = rows.reduce((a, c) => a + c.count, 0)
  return (
    <Cmd
      cmd="cleanup"
      args={{ class: 'all' }}
      label="Clean all finished"
      confirm={allConfirm(rows)}
      inert={count === 0}
      title={count === 0 ? NOTHING : 'Clean every class'}
      outline
      onArm={onArm}
    />
  )
}

const snapshotName = (plan: ResetPlan) => plan.snapshot.split('/').pop() ?? plan.snapshot
const copies = (n: number) => `${n} database ${n === 1 ? 'copy' : 'copies'}`
const held = (plan: ResetPlan) => plan.classes.filter(c => c.count > 0)

export const resetConfirm = (plan: ResetPlan) => {
  const goes = held(plan)
  const count = goes.reduce((a, c) => a + c.count, 0)
  const bytes = goes.reduce((a, c) => a + c.bytes, 0)
  return `Drops ${entries(count)} in ${goes.length} ${goes.length === 1 ? 'class' : 'classes'}, ${size(bytes)}. Open work stays. Snapshot ${snapshotName(plan)} replaces ${copies(plan.copies)}.`
}

function Tally({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5 pt-2">
      <div className={LABEL}>{title}</div>
      {children}
    </div>
  )
}

const TallyLine = ({ name, mono, value }: { name: string; mono?: boolean; value: string }) => (
  <div className="flex justify-between gap-3 text-[13px]">
    <span className={clsx('truncate', mono && 'font-mono')}>{name}</span>
    <span className="flex-none text-mute tabular-nums">{value}</span>
  </div>
)

function ResetDetails({ plan }: { plan: ResetPlan }) {
  const goes = held(plan)
  const count = goes.reduce((a, c) => a + c.count, 0)
  const bytes = goes.reduce((a, c) => a + c.bytes, 0)
  return (
    <>
      <Tally title={`Goes · ${figures(count, bytes)}`}>
        {goes.map(c => (
          <TallyLine key={c.class} name={c.class} mono value={figures(c.count, c.bytes)} />
        ))}
      </Tally>
      <Tally title="Stays">
        {plan.stays.map(s => (
          <TallyLine key={s.what} name={s.what} value={String(s.count)} />
        ))}
      </Tally>
      <Meta
        className="pt-2"
        items={[
          <span key="snapshot">
            Snapshot <code className="font-mono">{snapshotName(plan)}</code> replaces {copies(plan.copies)}.
          </span>,
          'patrol drains, restarts and the page reloads.',
        ]}
      />
    </>
  )
}

const RESET_REST = 'keeps open work'

// The Fresh start row: a tap opens what goes and stays, the second one runs `reset` and the page follows it.
function FreshStart({ plan }: { plan?: ResetPlan }) {
  const [armed, setArmed] = useState(false)
  const board = useBoard()
  const updating = useUpdate() !== null
  const row = board?.commands?.find(c => c.cmd === 'reset')
  const running = row?.state === 'queued' || row?.state === 'running'
  const busy = running || updating
  const open = armed && !!plan && !busy
  const confirm = plan ? resetConfirm(plan) : undefined
  const caption = running ? 'resetting' : RESET_REST
  let below: ReactNode
  if (running) {
    below = <Meta items={[row?.detail || 'draining', 'patrol restarts next, the page reloads by itself']} />
  } else if (open && plan) {
    below = <ResetDetails plan={plan} />
  }
  let title = 'Nothing counted yet'
  if (plan) title = open ? resetConfirm(plan) : 'Fresh start'
  return (
    <PatrolRow
      lead={<span className="w-4 flex-none" aria-hidden />}
      title="Fresh start"
      right={
        <>
          {open && <Cmd cmd="reset" label="Cancel" onPress={() => setArmed(false)} local />}
          <Cmd
            cmd="reset"
            label="Fresh start"
            outline={!open}
            solid={open}
            tone={open ? 'fail' : undefined}
            inert={!plan || busy}
            busy={busy}
            title={title}
            ariaLabel={open ? `Confirm: ${confirm}` : 'Fresh start'}
            onPress={() => {
              if (!open) return setArmed(true)
              setArmed(false)
              startUpdate('reset')
            }}
          />
        </>
      }
      below={below}
    >
      <div title={caption}>
        <Meta items={[caption]} className="truncate" />
      </div>
    </PatrolRow>
  )
}

export function Cleanup({ rows, reset }: { rows: CleanupClass[]; reset?: ResetPlan }) {
  const [armedAll, setArmedAll] = useState(false)
  const count = rows.reduce((a, c) => a + c.count, 0)
  const bytes = rows.reduce((a, c) => a + c.bytes, 0)
  return (
    <Section
      id="patrol-cleanup"
      title="Clean up"
      count={rows.length ? figures(count, bytes) : undefined}
      right={rows.length ? <CleanAll rows={rows} onArm={setArmedAll} /> : undefined}
      fixed
    >
      {rows.length ? (
        <>
          <CleanupHead />
          {armedAll && (
            <div className="px-4 pb-2">
              <Reason>{allConfirm(rows)}</Reason>
            </div>
          )}
          {rows.map(c => (
            <ClassRow key={c.class} c={c} />
          ))}
        </>
      ) : (
        <Empty>{NO_COUNTS}</Empty>
      )}
      <FreshStart plan={reset} />
    </Section>
  )
}
