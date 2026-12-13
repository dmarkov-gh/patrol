import { cleanup, render } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { Kit } from '../../features/page'
import { item, kitMocks, dryKitRows, slugsOf } from './pages-test-kit'

const mocks = kitMocks()

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})

describe('Leader blocks', () => {
  const at = (slug: string, fixture: string) => {
    const hash = '#/ui-kit/components/' + slug
    history.replaceState(null, '', '/?fixture=' + fixture + hash)
    return hash
  }

  dryKitRows(mocks, slugsOf('Leader blocks'), 2, 4)

  it('draws a questions block per waiting task, headed by the task, and none on an empty board', () => {
    const blocks = (fixture: string) => {
      cleanup()
      at('leaders-foreman', fixture)
      const c = render(<Kit section="components" slug="leaders-foreman" />).container
      return item(c, 'Tasks Your move')
    }
    expect(blocks('default')?.querySelector('#task-move-DEMO-101')).toBeTruthy()
    expect(blocks('empty')?.querySelector('[id^="task-move"]')).toBeNull()
  })
})
