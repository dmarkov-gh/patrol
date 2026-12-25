import { cleanup, render, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { PageFooter } from './block-layer'
import { type Walk } from './walk'

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

const acts = Array.from({ length: 10 }, (_, n) => `<button data-page-act>Act ${n}</button>`).join('')

it.each([
  ['on mount', acts, ''],
  ['after late content', '', acts],
])('names the command key without an animation frame %s', async (_, early, late) => {
  vi.stubGlobal('requestAnimationFrame', () => 0)
  document.body.innerHTML = `<main>${early}</main><div id="foot"></div>`
  const foot = document.getElementById('foot') ?? document.body
  const idle = () => {}
  const walk = { on: false, n: 0 } as unknown as Walk // eslint-disable-line @typescript-eslint/consistent-type-assertions
  render(<PageFooter walk={walk} page="p" to="" acts={() => []} route={[]} onActs={idle} onUp={idle} onKeys={idle} />, {
    container: foot,
  })
  const keys = () => [...foot.querySelectorAll('kbd')].map(k => k.textContent)
  await waitFor(() => expect(keys()).toContain('esc'))
  document.querySelector('main')?.insertAdjacentHTML('beforeend', late)
  await waitFor(() => expect(keys()).toContain(':'))
})
