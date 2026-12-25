import { memo } from 'react'

import { useBoard, useBoardKey } from '../../lib/store'
import { Board, IssueCard, Overview } from '../../features/issues'
import { STEWARD } from '../leader/leader'
import { LeaderBanterPage } from '../leader/page'

type Props = { id?: string; view?: string; q: string; setQ: (q: string) => void }

// The overview draws again only for a move of the slices it reads, not for every frame of the page.
const ShownOverview = memo(Overview)

const Issue = memo(function Issue({ id }: { id: string }) {
  const issue = useBoardKey(b => b.steward.issues.find(i => String(i.id) === id))
  return <IssueCard key={id} issue={issue} id={id} />
})

export function Steward({ id, view, q, setQ }: Props) {
  const b = useBoard()
  if (!b) return null
  if (id) return <Issue key={id} id={id} />
  if (view === 'board') return <Board />
  if (view === 'banter') return <LeaderBanterPage role={STEWARD} />
  return <ShownOverview q={q} setQ={setQ} />
}
