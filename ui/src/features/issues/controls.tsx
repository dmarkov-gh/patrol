import type { ControlRow } from '../../sdk'

const CELL = 'px-1.5 py-1 align-top'
const MARK = CELL + ' text-center'
const WHO = ['user', 'steward', 'author', 'patrol']

// The issue controls: who may do each thing to an issue and what it does, as `patrol issue controls` prints them.
export function ControlsTable({ rows }: { rows: ControlRow[] }) {
  return (
    <table className="w-full table-fixed border-collapse text-[11.5px]">
      <colgroup>
        <col className="w-[5.5rem]" />
        {WHO.map(w => (
          <col key={w} className="w-11" />
        ))}
        <col />
      </colgroup>
      <thead className="text-[10px] text-faint">
        <tr>
          <th className={CELL + ' text-left font-normal'}>Control</th>
          {WHO.map(w => (
            <th key={w} className="px-0 py-1 text-center align-top font-normal">
              {w[0].toUpperCase() + w.slice(1)}
            </th>
          ))}
          <th className={CELL + ' text-left font-normal'}>Does</th>
        </tr>
      </thead>
      <tbody>
        {rows.map(c => (
          <tr key={c.name} className="border-t border-line">
            <td className={CELL + ' font-mono break-words'}>{c.name}</td>
            {WHO.map(w => (
              <td key={w} className={MARK + (c.who.includes(w) ? ' text-fg' : ' text-faint')}>
                {c.who.includes(w) ? 'yes' : '-'}
              </td>
            ))}
            <td className={CELL + ' break-words text-mute'}>{c.line}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}
