import { memo, type ReactNode } from 'react'

import { LeaderBanterPage, STEWARD, useBoard, useBoardKey, usePanel } from '../../sdk'
import { Board } from './board'
import { IssueCard } from './issue-card'
import { Overview } from './overview'

type Props = {
  id?: string
  view?: string
  q: string
  setQ: (q: string) => void
  path?: ReactNode // the issue as columns under the hero, in Bridge
}

// The overview draws again only for a move of the slices it reads, not for every frame of the page.
const ShownOverview = memo(Overview)

const Issue = memo(function Issue({ id }: { id: string }) {
  const issue = useBoardKey(b => b.steward.issues.find(i => String(i.id) === id))
  return <IssueCard key={id} issue={issue} id={id} />
})

export function Steward({ id, view, q, setQ, path }: Props) {
  const b = useBoard()
  const panel = usePanel()
  if (!b) return null
  if (id && !path) return <Issue key={id} id={id} />
  if (view === 'board') return <Board />
  if (view === 'banter' && panel) return <LeaderBanterPage role={STEWARD} />
  return <ShownOverview q={q} setQ={setQ} path={path} />
}
