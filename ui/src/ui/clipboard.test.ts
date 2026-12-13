import { toast } from 'sonner'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { copyToClipboard } from './clipboard'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('copyToClipboard', () => {
  it.each([
    ['a rejected write', { writeText: () => Promise.reject(new Error('denied')) }],
    ['no clipboard', undefined],
  ])('toasts and skips done on %s', async (_, clipboard) => {
    vi.stubGlobal('navigator', { clipboard })
    const error = vi.spyOn(toast, 'error')
    const done = vi.fn()
    await copyToClipboard('text', done)
    expect(error).toHaveBeenCalledWith('Copy failed')
    expect(done).not.toHaveBeenCalled()
  })
})
