import { ColPick } from '../../api/tracker'
import { badge, type Badge } from '../../lib/board'
import { shipAsks, shipTasks } from '../../features/tasks'
import { reviewCards } from '../inspector/cards'

import type { Board } from '../../lib/types'

const counted = (n: number): Badge | null => (n ? { n, tone: 'you' } : null)

// A leader's badge counts the your-move rows its hero shows; any other item keeps the board's own badge.
export function navBadge(b: Board | null, id: string): Badge | null {
  if (!b) return null
  if (id === 'tasks') return counted(shipAsks(shipTasks(b)).length)
  if (id === 'reviews') return counted(reviewCards(b).filter(c => c.column === ColPick).length)
  return badge(b, id)
}
