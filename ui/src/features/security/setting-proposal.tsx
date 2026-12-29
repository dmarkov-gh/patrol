import clsx from 'clsx'
import { Fragment, type ReactNode, useRef, useState } from 'react'

import { DiffView, PanelContext, plural, recordKey, SettingChangeLine, useDeskKeys, usePanel } from '../../sdk'
import { SEG_BOX, segCls } from '../../sdk/patrol'
import { isAgreed, proposalDiff } from './proposals'

import type { Proposal } from '../../sdk'

type Side = 'rows' | 'file'
const SIDES: Side[] = ['rows', 'file']

const NOTE = 'border-t border-line px-3 py-2 text-12h break-words text-mute'

const Segments = ({ side, onPick }: { side: Side; onPick: (s: Side) => void }) => (
  <span role="radiogroup" aria-label="Shown" className={clsx(SEG_BOX, 'flex-none')}>
    {SIDES.map(s => (
      <button
        key={s}
        type="button"
        role="radio"
        aria-checked={side === s}
        onClick={() => onPick(s)}
        className={clsx('h-6 cursor-pointer px-2.5 text-12h phone:h-9 phone:px-3', segCls(side === s))}
      >
        {s}
      </button>
    ))}
  </span>
)

// `cue` is the key cap of the switch where the parent presses it; `keyed`: the card's own `l` turns it in Bridge.
export type CardProps = { p: Proposal; cue?: ReactNode; keyed?: boolean }

const CARD = '[data-setting-card]'

// The keys a proposal changes in config.yml as Settings rows, or the file's diff. `l` turns the card with the focus, else
// the first one. A switch has no file, so its row stands alone.
function ChangesCard({ p, cue, keyed }: CardProps) {
  const box = useRef<HTMLDivElement>(null)
  const lone = !!p.setting?.command
  const c = p.changes
  const rows = c?.rows ?? []
  const [picked, setPicked] = useState<Side>('rows')
  const unread = c?.waits || c?.error
  const both = !!c && !unread && !!p.patch
  const side = c && !unread ? picked : 'file'
  const flip = () => setPicked(side === 'rows' ? 'file' : 'rows')
  const own = !usePanel() && !!keyed && both
  const press = () => {
    const held = document.activeElement?.closest(CARD)
    if (held && held !== box.current) return false
    // The side the focus stands on unmounts.
    if (held)
      box.current?.querySelector<HTMLElement>('[role=radio][aria-checked=false]')?.focus({ preventScroll: true })
    flip()
    box.current?.scrollIntoView?.({ block: 'nearest' })
  }
  useDeskKeys([{ code: 'KeyL', once: true, run: press }], own)
  const cap = cue ?? (own && recordKey('l'))
  return (
    <div ref={box} data-setting-card={both || undefined} className="overflow-hidden rounded-lg border border-line">
      {!lone && (
        <div className="flex min-h-9 min-w-0 items-center gap-2 px-3 py-1.5">
          <span className="min-w-0 flex-1 truncate text-12 font-semibold tracking-wide text-mute uppercase">
            config.yml{c && !unread && ' · ' + plural(rows.length, 'key')}
          </span>
          {both && cap && (
            <button type="button" tabIndex={-1} aria-hidden onClick={flip}>
              {cap}
            </button>
          )}
          {both && <Segments side={side} onPick={setPicked} />}
        </div>
      )}
      {c?.waits && <div className={NOTE}>{c.waits}</div>}
      {c?.error && (
        <div role="alert" className={clsx(NOTE, 'tone t-fail')}>
          {c.error}
        </div>
      )}
      {side === 'file' && p.patch && (
        <div className="border-t border-line px-1 py-1.5">
          <PanelContext.Provider value={false}>
            <DiffView hunks diff={proposalDiff(p)} />
          </PanelContext.Provider>
        </div>
      )}
      {side === 'rows' &&
        rows.map(r => (
          <div key={r.feature + '.' + r.key} className={clsx(!lone && 'border-t border-line')}>
            <SettingChangeLine c={r} />
          </div>
        ))}
      {side === 'rows' && !rows.length && !c?.other && <div className={NOTE}>The file holds it already.</div>}
      {side === 'rows' && c?.other && (
        <div className={NOTE}>
          {rows.length
            ? 'The file also differs in something these rows do not show: comments, order or a hidden secret.'
            : 'No setting changes. The file differs in comments, order or a hidden secret.'}
          {both && (
            <>
              {' See '}
              <button
                type="button"
                data-stretched
                onClick={() => setPicked('file')}
                className="relative cursor-pointer text-accent phone:after:absolute phone:after:-bottom-2 phone:after:left-1/2 phone:after:h-[44px] phone:after:w-[44px] phone:after:-translate-x-1/2 phone:after:content-['']"
              >
                file
              </button>
              .
            </>
          )}
        </div>
      )}
    </div>
  )
}

// The agent's case for the value it recommends, drawn as plain text: patrol checks none of it.
function AgentCase({ s }: { s: NonNullable<Proposal['setting']> }) {
  const texts = [
    ['why', s.why],
    ['reading', s.reading],
    ['expected gain', s.expect],
    ['risk', s.risk],
    ['read after', s.read_after],
  ]
  return (
    <div className="t-claude border-l-2 border-[var(--t)] pl-2.5">
      <div className="text-label tracking-wide text-mute uppercase">{s.agent} writes · not checked by patrol</div>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4">
        {texts.map(([name, text]) => (
          <Fragment key={name}>
            <dt className="text-mute">{name}</dt>
            <dd className="min-w-0 break-words">{text}</dd>
          </Fragment>
        ))}
      </dl>
    </div>
  )
}

// A proposed config.yml: what it changes and, for a recommendation, the agent's case and why Apply is off.
export function SettingCard({ p, cue, keyed }: CardProps) {
  const s = p.setting
  return (
    <div className="flex min-w-0 flex-col gap-2 text-12h">
      {(p.changes || p.patch) && <ChangesCard p={p} cue={cue} keyed={keyed} />}
      {s?.doc && !p.changes?.rows.length && <p className="break-words text-mute">{s.doc}</p>}
      {s && <AgentCase s={s} />}
      {(s || p.conflict) && p.error && (
        <span role="alert" className="tone t-fail break-words">
          cannot apply: {p.error}
        </span>
      )}
      {isAgreed(p) && !p.conflict && (
        <span className="break-words text-mute">
          waits for reload: the running build does not take it yet, the reload writes it
        </span>
      )}
    </div>
  )
}
