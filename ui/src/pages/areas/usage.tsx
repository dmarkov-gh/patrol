import clsx from 'clsx'

import { accountKey, clockOf } from '../../lib/board'
import { windowLabel } from '../../lib/limit-window'
import { usePageClock } from '../../lib/store'
import { Meta, PTitle, RowFrame, ToneText } from '../../rows/parts'
import { Age, Dot, Until } from '../../ui/marks'
import { Empty, Section } from '../../ui/section'

import type { AccountUsage, AccountWindow } from '../../api/web'
import type { Tone } from '../../lib/types'

const FEATURES: Record<string, string> = { issues: 'Issues', tasks: 'Tasks', reviews: 'Reviews' }

export const accountTone = (a: AccountUsage): Tone => {
  if (a.state === 'rejected') return 'fail'
  return a.state === 'near' ? 'you' : 'done'
}

// The accounts the usage tab counts: rejected or near their threshold.
export const strained = (accounts: AccountUsage[]) => accounts.filter(a => a.state !== 'ok')

function stateText(a: AccountUsage) {
  if (a.state === 'rejected') return `rejected · holds until ${clockOf(a.rejected_until ?? 0)}`
  return a.state === 'near' ? 'near limit' : 'ok'
}

const UNSEEN_AFTER = 3600

function Bar({ w, threshold }: { w: AccountWindow; threshold: number }) {
  const now = usePageClock()
  const reset = !!w.reset
  const over = !reset && (w.status === 'rejected' || (threshold > 0 && w.percent >= threshold))
  const percent = reset ? 0 : Math.round(w.percent)
  const unseen = !reset && !!w.seen_at && now - w.seen_at > UNSEEN_AFTER
  return (
    <div className="flex min-w-0 items-center gap-2 text-[11.5px]">
      <span className="w-24 flex-none truncate font-mono text-mute" title={w.name}>
        {windowLabel(w.name)}
      </span>
      <span
        role="meter"
        aria-label={w.name}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        data-over={over || undefined}
        className="h-1.5 w-32 flex-none overflow-hidden rounded-full bg-line"
      >
        <span
          className={clsx('block h-full rounded-full', over ? 'bg-fail' : 'bg-accent')}
          style={{ width: `${reset ? 0 : Math.min(100, Math.max(0, w.percent))}%` }}
        />
      </span>
      {reset ? (
        <span className="text-faint">reset</span>
      ) : (
        <>
          <span className={clsx('w-9 flex-none text-right tabular-nums', over && 't-fail tone')}>{percent}%</span>
          {!!w.resets_at && (
            <span className="text-faint">
              resets in <Until epoch={w.resets_at} />
            </span>
          )}
          {unseen && (
            <span className="text-faint">
              seen <Age epoch={w.seen_at ?? 0} /> ago
            </span>
          )}
        </>
      )}
    </div>
  )
}

export function Account({ a }: { a: AccountUsage }) {
  const tone = accountTone(a)
  return (
    <RowFrame
      lead={<Dot tone={tone} />}
      title={
        <span className="flex min-w-0 gap-2 font-mono">
          <span className="shrink-0">{a.profile}</span>
          {a.account && (
            <span className="min-w-0 truncate text-faint" title={a.account}>
              {accountKey(a.account)}
            </span>
          )}
        </span>
      }
      end={<ToneText tone={tone}>{stateText(a)}</ToneText>}
    >
      {a.windows.length > 0 ? (
        <div className="mt-1 flex flex-col gap-1">
          {a.windows.map(w => (
            <Bar key={w.name} w={w} threshold={a.threshold} />
          ))}
        </div>
      ) : (
        <Meta items={['no usage seen yet']} />
      )}
    </RowFrame>
  )
}

function Held({ accounts }: { accounts: AccountUsage[] }) {
  const rejected = accounts.filter(a => a.state === 'rejected' && a.rejected_until)
  if (!rejected.length) return null
  return (
    <Section id="usage-held" title="Held by limit" count={rejected.length} fixed>
      {rejected.map(a => {
        const held = new Map((a.held ?? []).map(h => [h.feature, h.steps]))
        return (
          <RowFrame key={a.profile} lead={<Dot tone="fail" />} title={<PTitle>{a.profile} account</PTitle>}>
            <div className="flex flex-col gap-0.5 text-[12px]">
              {Object.entries(FEATURES).map(([name, label]) => (
                <div key={name} className="flex gap-2">
                  <span className="w-20 text-mute">{label}</span>
                  <span>
                    {held.get(name)
                      ? `${held.get(name)} ${held.get(name) === 1 ? 'step waits' : 'steps wait'}`
                      : 'nothing new starts'}{' '}
                    until {clockOf(a.rejected_until ?? 0)}
                  </span>
                </div>
              ))}
            </div>
          </RowFrame>
        )
      })}
    </Section>
  )
}

// What each Claude account reported per window, and the work waiting for a rejected limit to reset.
export function UsagePanel({ accounts }: { accounts: AccountUsage[] }) {
  const thresholds = [...new Set(accounts.map(a => a.threshold).filter(t => t > 0))].sort((a, b) => a - b)
  return (
    <>
      <Section id="usage-accounts" title="Accounts" count={accounts.length || undefined} fixed>
        {accounts.length ? (
          accounts.map(a => <Account key={a.profile} a={a} />)
        ) : (
          <Empty>No usage seen yet. It comes with the first session log.</Empty>
        )}
      </Section>
      <Held accounts={accounts} />
      <p className="px-3 py-1 text-[11.5px] text-faint">
        {thresholds.length
          ? `New work waits from ${thresholds.join('/')}% of any window; a rejected limit holds everything until it resets.`
          : 'A rejected limit holds everything until it resets.'}
      </p>
    </>
  )
}
