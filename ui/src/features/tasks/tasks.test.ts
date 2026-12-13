import { describe, expect, it } from 'vitest'

import { agentName } from '../../sdk'
import { testBoard } from '../../sdk/testing'
import { chatRepos, reposChatBlock } from './tasks'

import type { SessionRow } from '../../sdk'

describe('the repos chat launch', () => {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  const session = (name: string) => ({ name, state: 'running' }) as SessionRow

  it('is inert with the reason while the coder’s chat is open', () => {
    expect(reposChatBlock(testBoard({ sessions: [session('chat-agent-coder')] }))).toBe(
      `The chat with ${agentName('coder')} is open · close it first`,
    )
  })

  it('opens beside another agent’s chat or none', () => {
    expect(reposChatBlock(testBoard({ sessions: [session('chat-agent-designer')] }))).toBeUndefined()
    expect(reposChatBlock(testBoard())).toBeUndefined()
  })

  it('picks from the board’s repos but patrol', () => {
    const b = testBoard({ repos: ['patrol', 'acme/core', 'acme/lesson'] })
    expect(chatRepos(b)).toEqual(['acme/core', 'acme/lesson'])
  })
})
