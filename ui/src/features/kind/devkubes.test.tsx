import { cleanup, render } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { DevkubeLine, DevkubeWideRow } from './devkubes'

import type { DevkubeRow } from '../../sdk'

afterEach(cleanup)

const row: DevkubeRow = {
  context: 'kind-dev',
  namespace: 'pictures',
  holder: 'DEMO-102',
  worktree: '/repos/pictures/.claude/worktrees/DEMO-102',
  since: 1,
}

const text = (r: DevkubeRow, wide: boolean) => {
  const view = render(wide ? <DevkubeWideRow r={r} /> : <DevkubeLine r={r} />)
  return view.container.textContent ?? ''
}

describe('devkube rows', () => {
  it('say the holder is the research chat', () => {
    expect(text({ ...row, chat: true }, false)).toContain('held by DEMO-102 · research chat')
    cleanup()
    expect(text({ ...row, chat: true }, true)).toContain('held by DEMO-102 · research chat')
  })

  it('leave the chat out of a task holder', () => {
    expect(text(row, false)).not.toContain('research chat')
    cleanup()
    expect(text(row, true)).not.toContain('research chat')
  })
})
