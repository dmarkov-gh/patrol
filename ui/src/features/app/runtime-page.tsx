import { type ReactNode } from 'react'

import { commitStats, draftStats, unsentCount } from '../../sdk'

// What this tab knows about the page: numbers and component names, never a key or a text.
export type TabReading = {
  commits: ReturnType<typeof commitStats>
  unsent: number
  drafts: { count: number; bytes: number }
}

export async function readTab(): Promise<TabReading> {
  const drafts = await draftStats()
  return { commits: commitStats(), unsent: unsentCount(), drafts }
}

const MIB = 1 << 20
export const mib = (n: number) => (n / MIB >= 10 ? Math.round(n / MIB) : Math.round((n / MIB) * 10) / 10) + ' MB'
export const bytesText = (n: number) => (n < MIB ? Math.round((n / 1024) * 10) / 10 + ' KB' : mib(n))

export const heading = 'mb-1.5 text-label font-semibold tracking-wide text-mute uppercase'

// `live` marks a value that depends on when the page is read, which `preview diff` masks.
export function Tile({ value, label, live }: { value: string; label: ReactNode; live?: boolean }) {
  return (
    <div className="min-w-0 rounded-lg border border-line bg-panel px-2.5 py-1.5">
      <div data-live={live || undefined} className="truncate text-body font-semibold">
        {value}
      </div>
      <div className="truncate text-time text-mute">{label}</div>
    </div>
  )
}

export function CommitsTile({ tab }: { tab: TabReading }) {
  return <Tile value={String(tab.commits.perMin)} label="commits/min" live />
}

const SECTION_LABELS: Record<TabReading['commits']['sections'][number]['id'], string> = {
  issues: 'Issues',
  tasks: 'Tasks',
  reviews: 'Reviews',
  patrol: 'Patrol',
  shell: 'Shell',
}

export function SectionRows({ tab }: { tab: TabReading }) {
  return (
    <div>
      <div className={heading}>Sections · last hour</div>
      <table className="w-full text-12 tabular-nums">
        <thead>
          <tr className="text-time text-mute">
            <th />
            <th className="pl-4 text-right font-normal">commits</th>
            <th className="pl-4 text-right font-normal">components/commit</th>
          </tr>
        </thead>
        <tbody>
          {tab.commits.sections.map(s => (
            <tr
              key={s.id}
              title={s.id === 'patrol' ? 'Includes Runtime’s own 5 s poll while this block is open' : undefined}
            >
              <th className="py-0.5 text-left font-normal">{SECTION_LABELS[s.id]}</th>
              <td data-live className={s.commits ? 'pl-4 text-right' : 'pl-4 text-right text-mute'}>
                {s.commits}
              </td>
              <td data-live className="pl-4 text-right text-mute">
                {s.commits ? s.perCommit : '—'}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

const counted = (n: number, one: string, many = one + 's') => n + ' ' + (n === 1 ? one : many)

export function StorageLine({ tab }: { tab: TabReading }) {
  return (
    <div>
      <div className={heading}>Storage</div>
      <div className="text-12 text-mute">
        this tab: {counted(tab.unsent, 'unsent press', 'unsent presses')} · this browser:{' '}
        {counted(tab.drafts.count, 'draft')}, {bytesText(tab.drafts.bytes)}
      </div>
    </div>
  )
}
