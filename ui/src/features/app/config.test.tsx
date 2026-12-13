import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { KIT_CONFIG } from '../../sdk/testing'
import { ConfigBody, ConfigPage } from './config'

vi.mock('../../lib/api', () => ({ getConfig: async () => KIT_CONFIG }))

afterEach(cleanup)

describe('ConfigPage', () => {
  it('lists routes and folded groups with their set counts', async () => {
    localStorage.clear()
    render(<ConfigPage />)
    await waitFor(() => screen.getByText('Profiles by session'))
    expect(screen.getByRole('heading', { name: 'Config' })).toBeTruthy()
    expect(screen.getByText('default')).toBeTruthy()
    const meta = screen.getByRole('heading', { name: 'Config' }).parentElement?.parentElement?.nextElementSibling
    expect([...(meta?.children ?? [])].map(c => c.textContent)).toEqual(['1 set'])
    expect(screen.queryByText('contexts.stage')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /kube/ }))
    expect(screen.getByText('contexts.stage')).toBeTruthy()
    expect(screen.getByText('1 set · 2')).toBeTruthy()
  })

  it('shows only the set rows in set mode and keeps the choice across a remount', async () => {
    localStorage.clear()
    const view = render(<ConfigPage />)
    await waitFor(() => screen.getByText('Profiles by session'))
    fireEvent.click(screen.getByRole('button', { name: /kube/ }))
    expect(screen.getByText('timeout')).toBeTruthy()
    expect(screen.getByText('network')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: 'Set in the file' }))
    expect(screen.getByText('contexts.stage')).toBeTruthy()
    expect(screen.queryByText('timeout')).toBeNull()
    expect(screen.queryByText('network')).toBeNull()
    expect(screen.queryByText('Profiles by session')).toBeNull()
    expect(screen.getByText('/w/patrol/config.yml')).toBeTruthy()
    expect(screen.getByText('1 set · 2')).toBeTruthy()

    view.unmount()
    render(<ConfigPage />)
    await waitFor(() => screen.getByText('/w/patrol/config.yml'))
    expect(screen.queryByText('network')).toBeNull()
    expect(screen.queryByText('Profiles by session')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'All values' }))
    expect(screen.getByText('Profiles by session')).toBeTruthy()
    expect(screen.getByText('network')).toBeTruthy()
  })

  it('opens the group of an anchored row and gives the row its id', () => {
    const view = {
      ...KIT_CONFIG,
      sections: [
        { name: 'kube', rows: [{ key: 'timeout', value: '5s', set: false }] },
        {
          name: 'tuning',
          rows: [
            { key: 'issue_keep', value: '10', set: true },
            { key: 'disk_classes[0]', value: 'a', set: false },
            { key: 'disk_classes[1]', value: 'b', set: false },
          ],
        },
      ],
    }
    localStorage.clear()
    location.hash = '#/patrol/feature/app/config#config-tuning-issue_keep'
    const first = render(<ConfigBody view={view} />)
    expect(screen.getByText('issue_keep')).toBeTruthy()
    expect(screen.queryByText('timeout')).toBeNull()
    expect(first.container.querySelector('#config-tuning-issue_keep')?.textContent).toContain('issue_keep')
    first.unmount()

    location.hash = '#/patrol/feature/app/config#config-tuning-disk_classes'
    const second = render(<ConfigBody view={view} />)
    expect(second.container.querySelector('#config-tuning-disk_classes')?.textContent).toContain('disk_classes[0]')
    expect(second.container.querySelector('#config-tuning-disk_classes-1-')?.textContent).toContain('disk_classes[1]')
    second.unmount()
    location.hash = ''
  })

  it('shows the doc of a row under its key and nothing for a row without one', () => {
    const view = {
      ...KIT_CONFIG,
      sections: [
        {
          name: 'kube',
          rows: [
            { key: 'timeout', value: '5s', set: false, doc: 'how long one request may take' },
            { key: 'network', value: 'x', set: false },
          ],
        },
      ],
    }
    localStorage.clear()
    const { container } = render(<ConfigBody view={view} opened />)
    const doc = screen.getByText('how long one request may take')
    expect(doc.getAttribute('title')).toBe('how long one request may take')
    expect(doc.className).toContain('truncate')
    expect(screen.getByText('timeout').contains(doc)).toBe(false)
    expect(container.querySelectorAll('[data-doc]')).toHaveLength(1)
  })

  it('marks a set key equal to its default', () => {
    const view = {
      ...KIT_CONFIG,
      routes: [],
      sections: [
        {
          name: 'kube',
          rows: [
            { key: 'timeout', value: '5s', set: true, default: true },
            { key: 'network', value: 'x', set: true },
          ],
        },
      ],
    }
    localStorage.clear()
    render(<ConfigBody view={view} opened />)
    expect(screen.getAllByText('default')).toHaveLength(1)
    expect(screen.getByText('timeout').parentElement?.textContent).toContain('default')
    expect(screen.getByText('network').parentElement?.textContent).not.toContain('default')
  })

  it('shows the built-in value under a set row that differs', () => {
    const view = {
      ...KIT_CONFIG,
      routes: [],
      sections: [
        {
          name: 'kube',
          rows: [
            { key: 'retries', value: '5', set: true, builtin: '3' },
            { key: 'timeout', value: '5s', set: true },
          ],
        },
      ],
    }
    localStorage.clear()
    const { container } = render(<ConfigBody view={view} opened />)
    const b = container.querySelectorAll('[data-builtin]')
    expect(b).toHaveLength(1)
    expect(b[0].textContent).toBe('built-in: 3')
  })

  it('says nothing is set when no row is set', () => {
    const view = { ...KIT_CONFIG, sections: [{ name: 'network', rows: [{ key: 'hosts', value: '[]', set: false }] }] }
    render(<ConfigBody view={view} mode="set" />)
    expect(screen.getByText('Nothing is set in the file.')).toBeTruthy()
    expect(screen.queryByText('network')).toBeNull()
  })
})
