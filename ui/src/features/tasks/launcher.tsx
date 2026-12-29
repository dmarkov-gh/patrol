import { useState } from 'react'

import { DeskDialog, FormKeys, NEW_BOX_FILING, NEW_BOX_HINTS, NewBox, Segments, usePersistent } from '../../sdk'
import { reposChatBlock, reposChatButton } from './tasks'

import type { Board } from '../../sdk'

const REPOS = 'repos'
const REPOS_HINT = 'The coder writes code with you in new worktrees of the picked repos.'
const MODES = [
  { id: '', label: 'Chat' },
  { id: '/research', label: '/research' },
  { id: '/incident', label: '/incident' },
  { id: '/task-new', label: '/task-new' },
  { id: REPOS, label: 'Repos chat' },
]

type Picks = { mode?: string }
const NO_PICKS: Picks = {}

// A new chat by its mode, over the page in Bridge.
export function Launcher({ b, repos, onClose }: { b: Board; repos: boolean; onClose: () => void }) {
  const [picks, setPicks] = usePersistent('chat:picks', NO_PICKS)
  const [inRepos, setInRepos] = useState(repos)
  const [filing, setFiling] = usePersistent(NEW_BOX_FILING, false)
  const issue = filing && !inRepos
  const close = () => {
    setFiling(false)
    onClose()
  }
  const mode = inRepos ? REPOS : (picks.mode ?? '')
  const pick = (id: string) => {
    setInRepos(id === REPOS)
    if (id !== REPOS) setPicks(p => ({ ...p, mode: id }))
  }
  const hint = inRepos ? (reposChatBlock(b) ?? REPOS_HINT) : NEW_BOX_HINTS[mode]
  return (
    <DeskDialog label="New chat" onClose={close}>
      <FormKeys send="start" off={issue}>
        {!issue && <Segments tabs label="Mode" options={MODES} value={mode} onChange={pick} hint={hint} />}
        {inRepos ? (
          <div className="px-3 pt-1 pb-3">
            {reposChatButton(b, { inline: true, onClose: close, onDone: ok => ok && close() })}
          </div>
        ) : (
          <NewBox onStarted={close} onClose={close} onLeave={close} />
        )}
      </FormKeys>
    </DeskDialog>
  )
}
