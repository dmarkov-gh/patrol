import { cleanup, render } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { Kit } from '../../features/page'
import { item, kitMocks, modeKitRows } from './pages-test-kit'

kitMocks()

vi.mock('../../lib/fold', async orig => {
  const { useState } = await import('react')
  return { ...(await orig<typeof import('../../lib/fold')>()), useFold: () => useState(true) }
})

describe('Patrol and Team blocks modes', () => {
  const open = (slug: string, query: string) => {
    history.replaceState(null, '', '/?' + query + '#/ui-kit/components/' + slug)
    return render(<Kit section="components" slug={slug} />).container
  }
  const fixed = (slug: string, fixture: string) => open(slug, 'fixture=' + fixture)
  const text = (c: HTMLElement, name: string) => item(c, name)?.textContent ?? ''

  modeKitRows(0, 2)

  it('draws the job strip for all ok, mixed and all failed jobs and none for a job without runs', () => {
    const rest = fixed('patrol-bodies', 'default')
    const line = text(rest, 'JobLine')
    expect(line).toContain('20/20 ok')
    expect(line).toContain('13/20 ok')
    expect(line).toContain('0/20 ok')
    expect(item(rest, 'JobLine')?.querySelectorAll('svg[aria-label="last 20 runs"]')).toHaveLength(3)
  })

  it('shapes the patrol blocks by the fixture', () => {
    const failing = fixed('patrol-bodies', 'failing')
    expect(text(failing, 'CheckLine')).toContain('example-rules 1.5.0 -> 1.6.0')
    expect(text(failing, 'CheckLine')).toContain('api.example:443: connection refused')
    expect(text(failing, 'JobLine')).toContain('timed out after 2m0s')
    expect(text(failing, 'JobLine')).toContain('Items: exit status 1')
    expect(text(failing, 'PowerPanel')).toContain('start docker: exit 1')
    expect(text(failing, 'DeliveriesBody')).toContain('patrol not answering')
    expect(text(failing, 'SettingRows')).toContain('patrol not answering')
    expect(text(failing, 'Hold')).toContain('Reload after #405: new work waits for it')
    expect(text(failing, 'Hold')).toContain('Reload after a land: new work waits for it')
    expect(item(failing, 'Hold')?.querySelectorAll('button')).toHaveLength(1)
    cleanup()

    const waiting = fixed('patrol-bodies', 'waiting')
    expect(text(waiting, 'DeliveryList')).toContain('#398 sent back by the lead')
    expect(text(waiting, 'DeliveryList')).toContain('3/3')
    expect(text(waiting, 'JobLine')).toContain('held')
    expect(text(waiting, 'PowerPanel')).toContain('waking')
    cleanup()

    const empty = fixed('patrol-bodies', 'empty')
    expect(text(empty, 'DeliveryList')).toContain('No open deliveries.')
    expect(text(empty, 'SettingRows')).toContain('No settings.')
    expect(text(empty, 'Disk')).toContain('No samples yet.')
    expect(text(empty, 'JobLine')).toContain('no job: nothing drawn')
    cleanup()

    const loading = fixed('patrol-bodies', 'loading')
    expect(text(loading, 'DeliveriesBody')).toContain('loading: nothing drawn')
    expect(item(loading, 'SettingRows')?.querySelector('.shimmer')).not.toBeNull()
    expect(text(loading, 'PowerPanel')).toContain('no reading yet')
    cleanup()

    const repos = fixed('patrol-repos', 'failing')
    expect(text(repos, 'ReposList')).toContain('no checkout')
    expect(text(repos, 'RepoCard')).toContain('not a git repository')
    expect(text(repos, 'RepoCard')).toContain('No such repo.')
    cleanup()

    const long = fixed('patrol-areas', 'long')
    expect(text(long, 'UsagePanel')).toContain('work-lesson-reconciliation-sandbox-eu-central')
    cleanup()
    expect(text(fixed('patrol-repos', 'long'), 'ReposList')).toContain('Show more')
  })

  it('draws the window, Skeleton and error states of both bus lists in the default fixture', () => {
    const c = fixed('patrol-bodies', 'default')
    for (const name of ['DeliveriesBody', 'SubscriptionList']) {
      const states = item(c, name)?.textContent ?? ''
      expect(states, name).toMatch(/Show more \d+/)
      expect(states, name).toContain('past the window: Show more M')
      expect(states, name).toContain('loading: the Skeleton the page draws')
      expect(states, name).toContain('patrol not answering')
    }
  })
})
