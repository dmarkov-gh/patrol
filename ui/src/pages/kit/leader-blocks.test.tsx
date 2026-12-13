import { cleanup, render, waitFor } from '@testing-library/react'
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

  dryKitRows(mocks, slugsOf('Leader blocks'), 0, 4)

  it('shapes the review blocks by the fixture', async () => {
    at('leaders-reviews', 'failing')
    const failing = render(<Kit section="components" slug="leaders-reviews" />).container
    expect(item(failing, 'Rules')?.textContent).toContain('bob is not in team.developers')
    const closed = item(failing, 'ReviewLine')?.textContent
    expect(closed).toContain('Fix a typo in the docs')
    expect(closed).toContain('Tidy the lesson tests')
    cleanup()
    at('leaders-reviews', 'default')
    const shown = render(<Kit section="components" slug="leaders-reviews" />).container
    await waitFor(() => expect(item(shown, 'ReviewPage')?.querySelector('#text-description-v2')).not.toBeNull())
    const page = item(shown, 'ReviewPage')
    expect(page?.textContent).toContain('Adds the lesson export')
    expect(page?.querySelector('#text-description-v2')).not.toBeNull()
    expect(page?.querySelector('#text-summary-v1')).not.toBeNull()
    expect(page?.textContent).toContain('The split loses a quoted argument.')
    expect(page?.textContent).toContain('git push origin')
    expect(page?.querySelectorAll('[aria-label="Go to chat"]').length).toBe(2)
    expect(page?.querySelectorAll('[aria-label="Close chat"]').length).toBe(1)
    expect(page?.querySelectorAll('[aria-label^="Confirm: Close the chat?"]').length).toBe(1)
    expect(page?.querySelectorAll('[aria-label="Chat"]').length).toBe(6)
    expect(page?.querySelectorAll('[aria-label="Chat"][aria-disabled="true"]').length).toBe(1)
    cleanup()
    at('leaders-reviews', 'loading')
    const loading = render(<Kit section="components" slug="leaders-reviews" />).container
    expect(item(loading, 'ReviewPage')?.querySelector('[aria-label="Texts"]')).toBeNull()
    cleanup()
    at('leaders-reviews', 'empty')
    const empty = render(<Kit section="components" slug="leaders-reviews" />).container
    expect(item(empty, 'Rules')?.textContent).toContain('takes no MR')
    expect(item(empty, 'ReviewLine')?.textContent).toContain('no closed review')
    expect(item(empty, 'ReviewPage')?.querySelector('[aria-label="Texts"]')).toBeNull()
    expect(item(empty, 'ReviewPage')?.querySelector('#review-talk')).toBeNull()
  })
})
