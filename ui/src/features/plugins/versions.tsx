import clsx from 'clsx'

import { Empty, ShowMore, ToneText, usePanel, useShown } from '../../sdk'

import type { PluginVersion } from '../../sdk'

type Row = PluginVersion & { profiles: string[] }

export const isBehind = (p: PluginVersion): boolean => !!p.version && !!p.latest && p.version !== p.latest

// One row per plugin of a marketplace at one pair of versions, naming its profiles; marketplaces stay together.
function pluginRows(list: PluginVersion[]): Row[] {
  const rows = new Map<string, Row>()
  for (const p of list) {
    const key = JSON.stringify([p.marketplace, p.plugin, p.version, p.latest])
    const row = rows.get(key)
    if (row) row.profiles.push(p.profile)
    else rows.set(key, { ...p, profiles: [p.profile] })
  }
  const markets = [...new Set(list.map(p => p.marketplace))]
  return [...rows.values()].sort((a, b) => markets.indexOf(a.marketplace) - markets.indexOf(b.marketplace))
}

// A full commit sha is cut to 7 digits.
const short = (v: string) => (/^[0-9a-f]{40}$/.test(v) ? v.slice(0, 7) : v)

// The plugins of the listed marketplaces at their clones' versions, and what Update does to them.
export function PluginVersions({ list, off }: { list: PluginVersion[]; off: boolean }) {
  const { shown, hidden, more } = useShown(pluginRows(list))
  const panel = usePanel()
  return (
    <div className="flex min-w-0 flex-col gap-2">
      {!off && list.some(isBehind) && (
        <p className={clsx('text-[12.5px] text-mute', panel && 'px-3')}>
          Update is a command of this page, not the feature&apos;s check or job. It runs{' '}
          <code>claude plugin marketplace update</code> for every marketplace in every profile (a missing clone is
          added), then rereads the versions. These are the versions in the marketplace clones: Update never runs{' '}
          <code>claude plugin update</code>, so installed plugins stay as they are.
        </p>
      )}
      <div className={clsx(!panel && 'card overflow-hidden')}>
        {!shown.length && <Empty>No plugin versions read yet.</Empty>}
        {shown.map((r, i) => {
          const heads = r.marketplace !== shown[i - 1]?.marketplace
          const profiles = r.profiles.join(', ')
          const behind = isBehind(r)
          return (
            <div
              key={JSON.stringify([r.marketplace, r.plugin, r.version, r.latest])}
              className="border-t border-line first:border-t-0"
            >
              {heads && <h3 className="px-3 py-1.5 text-[11.5px] font-semibold text-mute">{r.marketplace}</h3>}
              <div
                data-plugin={r.plugin}
                className={clsx(
                  'flex min-w-0 items-baseline gap-x-2 px-3 py-2 text-[13px]',
                  heads && 'border-t border-line',
                )}
              >
                <div className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2">
                  <span className="max-w-full truncate" title={r.plugin}>
                    {r.plugin}
                  </span>
                  <span className="max-w-full truncate text-[11.5px] text-faint" title={profiles}>
                    {profiles}
                  </span>
                </div>
                <span
                  className="flex-none font-mono text-[12px]"
                  title={behind ? `${r.version} -> ${r.latest}` : r.version}
                >
                  {short(r.version) || '—'}
                  {behind && <ToneText tone="idle"> -&gt; {short(r.latest)}</ToneText>}
                </span>
              </div>
            </div>
          )
        })}
        <ShowMore hidden={hidden} onShow={more} />
      </div>
    </div>
  )
}
