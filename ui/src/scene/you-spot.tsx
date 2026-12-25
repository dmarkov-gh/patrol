import { Hand } from 'lucide-react'
import { motion, useReducedMotion } from 'motion/react'

import { Critter } from './critter'
import { spotOf } from './spot-kinds'
import { Spot } from './spots'
import { useBoard, useNow } from '../lib/store'

import type { UserAct } from '../lib/types'

const SHOWN_S = 60

const SAID: Record<string, string> = {
  'review-verdict': 'gave a verdict',
  post: 'posted findings',
  'proposal-apply': 'applied a file',
  'proposal-reject': 'rejected a file',
  stage: 'deployed to stage',
  merge: 'merged',
  tag: 'tagged',
  prod: 'deployed to prod',
  answer: 'answered the steward',
}

function said(a: UserAct) {
  if (a.kind !== 'comment') return SAID[a.kind] ?? a.kind
  if (a.target.startsWith('area:')) return 'wrote to the leader'
  return a.target.startsWith('task:') ? 'wrote to the planner' : 'commented'
}

// The user's latest act on a target `match` takes, for SHOWN_S seconds after it.
export function useUserAct(match: (target: string) => boolean): UserAct | undefined {
  const acts = useBoard()?.user_acts ?? []
  const now = useNow(5000) / 1000
  return acts.findLast(a => now - a.at < SHOWN_S && match(a.target))
}

// The you kind: the user's latest act on the scene, its chip the act's first word.
export const youSpot = (act: UserAct) =>
  spotOf('you', <YouSpot key="you" act={act} />, { chip: { text: said(act).split(' ')[0] } })

// The sloth walks onto the scene for what the user just did.
export function YouSpot({ act, wide }: { act: UserAct; wide?: boolean }) {
  const calm = useReducedMotion()
  return (
    <Spot key="you" icon={Hand} label="You" text={said(act)} wide={wide}>
      <motion.span
        className="flex-none"
        initial={calm ? false : { x: -24, opacity: 0 }}
        animate={{ x: 0, opacity: 1 }}
        transition={{ type: 'spring', stiffness: 260, damping: 18 }}
      >
        <Critter kind="user" name="you" mood="busy" size={30} />
      </motion.span>
    </Spot>
  )
}
