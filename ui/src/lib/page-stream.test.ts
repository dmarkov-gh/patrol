// @ts-expect-error -- the UI has no @types/node
import { TransformStream as NodeTransform } from 'node:stream/web'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { CLOSED, OPEN, openStream } from './page-stream'

// jsdom has no TransformStream of its own.
const Transform: typeof TransformStream = NodeTransform

const text = new TextEncoder()

// A stream patrol answers, fed by hand.
function served() {
  let signal: AbortSignal | null | undefined
  const { readable, writable } = new Transform<Uint8Array<ArrayBuffer>, Uint8Array<ArrayBuffer>>()
  const to = writable.getWriter()
  vi.stubGlobal('fetch', async (_: string, init?: RequestInit) => {
    signal = init?.signal
    return new Response(readable)
  })
  return {
    send: (chunk: string | Uint8Array<ArrayBuffer>) =>
      void to.write(typeof chunk === 'string' ? text.encode(chunk) : chunk),
    end: () => void to.close(),
    aborted: () => signal?.aborted,
  }
}

function listen() {
  const heard: [string, string][] = []
  const es = openStream('/patrol/api/stream')
  const onerror = vi.fn()
  es.onerror = onerror
  es.onmessage = ev => heard.push(['message', ev.data])
  es.addEventListener('patch', ev => heard.push(['patch', ev.data]))
  return { es, heard, onerror }
}

describe('the stream of a page with a credential', () => {
  beforeEach(() => {
    document.head.innerHTML = '<meta name="patrol-keyed">'
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    document.head.innerHTML = ''
  })

  it('gives whole frames however the chunks fall', async () => {
    const from = served()
    const { es, heard } = listen()
    const cut = text.encode('data: é\n\n')
    from.send(': hello\n\nda')
    from.send('ta: {"a":1}\n')
    from.send('\nevent: patch\r\ndata: one\r\ndata:two\r\n\r\n')
    from.send(cut.slice(0, 7))
    from.send(cut.slice(7))
    from.send('event: other\ndata: unheard\n\ndata: torn')
    await vi.waitFor(() =>
      expect(heard).toEqual([
        ['message', '{"a":1}'],
        ['patch', 'one\ntwo'],
        ['message', 'é'],
      ]),
    )
    expect(es.readyState).toBe(OPEN)
  })

  it('tells a lost connection from an HTTP error', async () => {
    const from = served()
    const lost = listen()
    from.end()
    await vi.waitFor(() => expect(lost.onerror).toHaveBeenCalledTimes(1))
    expect(lost.es.readyState).toBe(0)

    vi.stubGlobal('fetch', async () => new Response('no', { status: 503 }))
    const failed = listen()
    await vi.waitFor(() => expect(failed.onerror).toHaveBeenCalledTimes(1))
    expect(failed.es.readyState).toBe(CLOSED)
  })

  it('gives nothing once closed, the frames of the same chunk included', async () => {
    const from = served()
    const { es, heard, onerror } = listen()
    es.onmessage = ev => {
      heard.push(['message', ev.data])
      es.close()
    }
    from.send('data: 1\n\ndata: 2\n\n')
    await vi.waitFor(() => expect(from.aborted()).toBe(true))
    from.end()
    await new Promise(done => setTimeout(done))
    expect(heard).toEqual([['message', '1']])
    expect(onerror).not.toHaveBeenCalled()
  })
})
