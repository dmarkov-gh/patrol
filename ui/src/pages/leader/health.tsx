import * as DM from '@radix-ui/react-dropdown-menu'
import clsx from 'clsx'
import { Fragment, useRef, useState, type ReactNode } from 'react'

import { usePanel } from '../../lib/route'
import { useBoardKey } from '../../lib/store'
import { useDeskKeys } from '../../ui/desk-keys'
import { Age, Kbd } from '../../ui/marks'
import { recordHref } from '../../ui/record-link'
import { BottomFade, TopFade, useEdges } from '../../ui/scroll-fade'
import { leaderCard } from './leader'

import type { BoardHealth as Health, HealthFigure, HealthFinding } from '../../api/web'

// The rule whose findings show on their figure, not in the list.
const FIGURES = 'figures'
const CLOCK = /(?:,? since|, the first at) \d\d-\d\d \d\d:\d\d/g
const REF = /(#\d+)/

// The finding's head line and the lines under it, without clock times: the age stands beside them.
function linesOf(text: string): [string, string[]] {
  const [first, ...rest] = text.replace(CLOCK, '').split('\n')
  const head = first.replace(/:$/, '').replace("the user's", 'your')
  return [head.charAt(0).toUpperCase() + head.slice(1), rest.map(l => l.trim())]
}

// `link` wraps each `#N` link, as a menu makes it an item.
function Refs({ text, link = a => a }: { text: string; link?: (a: ReactNode) => ReactNode }) {
  return text.split(REF).map((part, n) => (
    <Fragment key={n}>
      {n % 2 ? (
        link(
          <a href={recordHref('item', part.slice(1))} className="font-mono text-accent hover:underline">
            {part}
          </a>,
        )
      ) : (
        <>{part}</>
      )}
    </Fragment>
  ))
}

const Since = ({ at }: { at: number }) => <Age epoch={at} className="flex-none text-time text-faint" />

function Figure({ f, since }: { f: HealthFigure; since?: number }) {
  return (
    <div className="min-w-0">
      <div className={clsx('text-title font-medium tabular-nums', f.off && 't-fail tone')}>{f.value || '—'}</div>
      <div className="text-meta text-mute">{f.label}</div>
      {f.usual && (
        <div className="text-time text-faint">
          usually {f.usual}
          {f.off && since !== undefined && (
            <>
              {' · above '}
              <Age epoch={since} />
            </>
          )}
        </div>
      )}
    </div>
  )
}

function Figures({ health }: { health: Health }) {
  const figures = health.figures ?? []
  if (!figures.some(f => f.usual))
    return (
      <p className="text-body text-mute">
        Too little data for figures yet: they need 10 items in the last 7 days and 3 weeks before.
      </p>
    )
  const since = (name: string) => health.findings?.find(f => f.rule === FIGURES && f.subject === name)?.since
  return (
    <div className="grid grid-cols-2 gap-x-4 gap-y-2 @lg:grid-cols-4">
      {figures.map(f => (
        <Figure key={f.name} f={f} since={since(f.name)} />
      ))}
    </div>
  )
}

const Head = ({ right }: { right?: ReactNode }) => (
  <div className="mb-2 flex items-center gap-2">
    <h2 className="text-label tracking-wide text-mute uppercase">Health</h2>
    <span className="text-time text-faint">last 7 days</span>
    {right && <span className="ml-auto">{right}</span>}
  </div>
)

const ROW = 'border-t border-line py-1.5 text-body'
const SUB = 'ml-1 border-l border-line pl-3 text-meta text-mute'
const MORE = 'cursor-pointer text-body text-accent hover:underline'
const NOTHING = <div className={clsx(ROW, 'text-mute')}>Nothing stuck</div>

const PANEL_ROWS = 3
const PANEL_SUBS = 2
const BAND_ROWS = 2

function PanelFinding({ f }: { f: HealthFinding }) {
  const [open, setOpen] = useState(false)
  const [head, subs] = linesOf(f.text)
  const shown = open ? subs : subs.slice(0, PANEL_SUBS)
  return (
    <li className={ROW}>
      <div className="flex items-baseline gap-2">
        <span className="min-w-0 flex-1 break-words">
          <Refs text={head} />
        </span>
        <Since at={f.since} />
      </div>
      {!!subs.length && (
        <div className={SUB}>
          {shown.map((l, n) => (
            <div key={n} className={clsx(!open && 'truncate')} title={l}>
              <Refs text={l} />
            </div>
          ))}
          {subs.length > shown.length && (
            <button type="button" onClick={() => setOpen(true)} className={MORE}>
              +{subs.length - shown.length} more
            </button>
          )}
        </div>
      )}
    </li>
  )
}

// Lookout: the panel under the hero.
function Stacked({ health, found }: { health: Health; found: HealthFinding[] }) {
  const [all, setAll] = useState(false)
  const shown = all ? found : found.slice(0, PANEL_ROWS)
  return (
    <section aria-label="Health" className="border-b border-line px-3 py-3">
      <Head />
      <Figures health={health} />
      <div className="mt-2">
        {found.length ? (
          <ul>
            {shown.map(f => (
              <PanelFinding key={f.rule + f.subject} f={f} />
            ))}
          </ul>
        ) : (
          NOTHING
        )}
        {found.length > shown.length && (
          <button type="button" onClick={() => setAll(true)} className={MORE}>
            Show {found.length - shown.length} more
          </button>
        )}
      </div>
    </section>
  )
}

const menuLink = (a: ReactNode) => <DM.Item asChild>{a}</DM.Item>

function Scrolled({ children }: { children: ReactNode }) {
  const { ref, top, bottom } = useEdges()
  return (
    <div ref={ref} className="min-h-0 scroll-py-8 [scrollbar-width:none] overflow-y-auto [&::-webkit-scrollbar]:hidden">
      <TopFade show={top} />
      <div>{children}</div>
      <BottomFade show={bottom} />
    </div>
  )
}

// Bridge: two findings under the scene, all of them in an overlay on `h` or a click.
function Banded({ health, found }: { health: Health; found: HealthFinding[] }) {
  const [open, setOpen] = useState(false)
  const from = useRef<Element | null>(null)
  const show = (on: boolean) => {
    if (on) from.current = document.activeElement
    setOpen(on)
  }
  useDeskKeys(
    [
      {
        code: 'KeyH',
        away: true,
        run: () => {
          if (!found.length) return false
          show(true)
        },
      },
    ],
    true,
    true,
  )
  const more = found.length - BAND_ROWS
  return (
    <section aria-label="Health" className="mt-3">
      <DM.Root modal={false} open={open} onOpenChange={show}>
        <Head
          right={
            !!found.length && (
              <DM.Trigger asChild>
                <button type="button" title="All findings" aria-label="All findings" className="cursor-pointer">
                  <Kbd>h</Kbd>
                </button>
              </DM.Trigger>
            )
          }
        />
        <Figures health={health} />
        <div className="mt-2">
          {found.length ? (
            <ul>
              {found.slice(0, BAND_ROWS).map(f => {
                const [head] = linesOf(f.text)
                return (
                  <li key={f.rule + f.subject} className={clsx(ROW, 'flex items-baseline gap-2')}>
                    <span className="min-w-0 flex-1 truncate" title={head}>
                      <Refs text={head} />
                    </span>
                    <Since at={f.since} />
                  </li>
                )
              })}
            </ul>
          ) : (
            NOTHING
          )}
          {more > 0 && (
            <button type="button" onClick={() => show(true)} className={MORE}>
              +{more} more
            </button>
          )}
        </div>
        <DM.Portal>
          <DM.Content
            align="end"
            sideOffset={6}
            collisionPadding={8}
            onCloseAutoFocus={e => {
              e.preventDefault()
              // A click outside has already moved the focus.
              if (document.activeElement && document.activeElement !== document.body) return
              if (from.current instanceof HTMLElement) from.current.focus({ preventScroll: true })
            }}
            className="z-50 flex max-h-(--radix-dropdown-menu-content-available-height) w-[min(40rem,var(--radix-dropdown-menu-content-available-width))] flex-col rounded-xl border border-line bg-panel p-3 shadow-2xl shadow-black/20"
          >
            <div className="mb-1.5 flex items-baseline gap-2">
              <span className="text-label tracking-wide text-mute uppercase">Health · standing {found.length}</span>
              <span className="ml-auto text-time text-faint">↑↓ move · ⏎ open · esc close</span>
            </div>
            <Scrolled>
              {found.map(f => {
                const [head, subs] = linesOf(f.text)
                return (
                  <div key={f.rule + f.subject} className={ROW}>
                    <div className="flex items-baseline gap-2">
                      <span className="min-w-0 flex-1 break-words">
                        <Refs text={head} link={menuLink} />
                      </span>
                      <Since at={f.since} />
                    </div>
                    {!!subs.length && (
                      <div className={SUB}>
                        {subs.map((l, n) => (
                          <div key={n} className="break-words">
                            <Refs text={l} link={menuLink} />
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                )
              })}
            </Scrolled>
          </DM.Content>
        </DM.Portal>
      </DM.Root>
    </section>
  )
}

// A leader's board figures beside their usual level and its standing findings.
export function BoardHealth({ role }: { role: string }) {
  const health = useBoardKey(b => leaderCard(b, role).health)
  const panel = usePanel()
  if (!health) return null
  const found = (health.findings ?? []).filter(f => f.rule !== FIGURES)
  return panel ? <Stacked health={health} found={found} /> : <Banded health={health} found={found} />
}
