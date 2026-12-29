import { render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { fileHref } from '../lib/api'
import { rawFile } from '../lib/entry'
import { FileImg } from '../ui/file-img'
import { RawFile } from './raw-file'

const FILE = '/patrol/api/delivery/3/file/1'

const answer = (body: string, type: string) =>
  vi.stubGlobal('fetch', async () => new Response(body, { headers: { 'Content-Type': type } }))

describe('a patrol file on a page with a credential', () => {
  const made: Blob[] = []
  const revoke = vi.fn()
  beforeEach(() => {
    made.length = 0
    revoke.mockClear()
    document.head.innerHTML = '<meta name="patrol-keyed">'
    vi.spyOn(URL, 'createObjectURL').mockImplementation(b => {
      if (b instanceof Blob) made.push(b)
      return 'blob:' + made.length
    })
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(revoke)
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    document.head.innerHTML = ''
    history.replaceState(null, '', '/')
  })

  it('opens by a page link that names it', () => {
    history.replaceState(null, '', fileHref(FILE + '?a=1&b=2'))
    expect(location.pathname).toBe('/patrol')
    expect(rawFile()).toBe(FILE + '?a=1&b=2')
    expect(fileHref('https://example.com/a')).toBe('https://example.com/a')
    history.replaceState(null, '', '/patrol?file=https%3A%2F%2Fexample.com')
    expect(rawFile()).toBe('')
  })

  it('is a plain link where the page needs no credential', () => {
    document.head.innerHTML = ''
    expect(fileHref(FILE)).toBe(FILE)
  })

  it.each(['text/html; charset=utf-8', 'image/svg+xml', 'application/json'])('draws %s as text', async type => {
    answer('<b>hi</b>', type)
    render(<RawFile path={FILE} />)
    expect(await screen.findByText('<b>hi</b>')).toBeInstanceOf(HTMLPreElement)
    expect(made).toHaveLength(0)
  })

  it('draws a picture and drops its object URL when it leaves', async () => {
    answer('png', 'image/png')
    const { unmount } = render(<RawFile path={FILE} />)
    expect((await screen.findByRole('img')).getAttribute('src')).toBe('blob:1')
    expect(made[0].type).toBe('image/png')
    unmount()
    expect(revoke).toHaveBeenCalledWith('blob:1')
  })

  it('shows why a file did not load', async () => {
    vi.stubGlobal('fetch', async () => new Response('no such file\n', { status: 404 }))
    render(<RawFile path={FILE} />)
    expect(screen.getByRole('status')).toBeTruthy()
    expect(await screen.findByText('no such file')).toBeTruthy()
    expect(screen.queryByRole('status')).toBeNull()
  })

  it('fetches an image of the page, and leaves one patrol does not serve to the browser', async () => {
    answer('png', 'image/png')
    const { rerender } = render(<FileImg src={FILE} alt="shot" />)
    expect(screen.queryByAltText('shot')).toBeNull()
    await vi.waitFor(() => expect(screen.getByAltText('shot').getAttribute('src')).toBe('blob:1'))
    rerender(<FileImg src="data:image/png;base64,AA" alt="shot" />)
    expect(screen.getByAltText('shot').getAttribute('src')).toBe('data:image/png;base64,AA')
    expect(revoke).toHaveBeenCalledWith('blob:1')
  })

  it('fetches an image again when its src returns before the other one answered', async () => {
    const other = FILE + '2'
    const png = () => new Response('png', { headers: { 'Content-Type': 'image/png' } })
    let answerThird: (r: Response) => void = () => {}
    const second = new Promise<Response>(() => {})
    const third = new Promise<Response>(resolve => (answerThird = resolve))
    vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(png()).mockReturnValueOnce(second).mockReturnValueOnce(third))
    const { container, rerender } = render(<FileImg src={FILE} alt="shot" />)
    await screen.findByAltText('shot')
    rerender(<FileImg src={other} alt="shot" />)
    rerender(<FileImg src={FILE} alt="shot" />)
    expect(container.querySelector('img')?.getAttribute('src')).toBeNull()
    expect(screen.queryByAltText('shot')).toBeNull()
    answerThird(png())
    expect((await screen.findByAltText('shot')).getAttribute('src')).toBe('blob:2')
  })
})
