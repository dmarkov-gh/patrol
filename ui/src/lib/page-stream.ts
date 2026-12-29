import { keyed, pageFetch } from './credential'

type Heard = (ev: MessageEvent<string>) => void

// What the page uses of an EventSource.
export type PageEvents = {
  onmessage: Heard | null
  onopen: ((ev: Event) => void) | null
  onerror: ((ev: Event) => void) | null
  readonly readyState: number
  addEventListener(name: string, heard: Heard): void
  close(): void
}

// EventSource's own states.
const CONNECTING = 0
export const OPEN = 1
export const CLOSED = 2

// Takes the stream's text in chunks and gives each whole frame's event name and data.
function frames(give: (name: string, data: string) => void) {
  let rest = ''
  let name = ''
  let data: string[] = []
  const line = (l: string) => {
    if (l === '') {
      if (data.length) give(name || 'message', data.join('\n'))
      name = ''
      data = []
      return
    }
    const at = l.indexOf(':')
    const field = at < 0 ? l : l.slice(0, at)
    const value = at < 0 ? '' : l.slice(at + 1).replace(/^ /, '')
    if (field === 'event') name = value
    else if (field === 'data') data.push(value)
  }
  return (chunk: string) => {
    const lines = (rest + chunk).split('\n')
    rest = lines.pop() ?? ''
    for (const l of lines) line(l.endsWith('\r') ? l.slice(0, -1) : l)
  }
}

// An EventSource sends no header, so a page with a credential reads its stream by fetch.
class FetchStream implements PageEvents {
  onmessage: Heard | null = null
  onopen: ((ev: Event) => void) | null = null
  onerror: ((ev: Event) => void) | null = null
  readyState = CONNECTING
  private readonly heard = new Map<string, Heard[]>()
  private readonly stop = new AbortController()

  constructor(url: string) {
    void this.read(url)
  }

  addEventListener(name: string, heard: Heard) {
    this.heard.set(name, [...(this.heard.get(name) ?? []), heard])
  }

  close() {
    this.readyState = CLOSED
    this.stop.abort()
  }

  private async read(url: string) {
    const { signal } = this.stop
    try {
      const r = await pageFetch(url, { cache: 'no-store', headers: { Accept: 'text/event-stream' }, signal })
      if (!r.ok || !r.body) {
        this.fail(CLOSED)
        return
      }
      if (signal.aborted) return
      this.readyState = OPEN
      this.onopen?.(new Event('open'))
      const take = frames((name, data) => this.give(name, data))
      const text = new TextDecoder()
      const reader = r.body.getReader()
      for (let got = await reader.read(); !got.done; got = await reader.read())
        take(text.decode(got.value, { stream: true }))
    } catch {
      /* the connection is lost */
    }
    this.fail(CONNECTING)
  }

  private give(name: string, data: string) {
    const ev = new MessageEvent<string>(name, { data })
    const all = name === 'message' ? [this.onmessage] : (this.heard.get(name) ?? [])
    for (const l of all) {
      if (this.stop.signal.aborted) return
      try {
        l?.(ev)
      } catch (e) {
        reportError(e) // a listener's error is no lost connection
      }
    }
  }

  private fail(state: number) {
    if (this.stop.signal.aborted) return
    this.readyState = state
    this.onerror?.(new Event('error'))
  }
}

export const openStream = (url: string): PageEvents => (keyed() ? new FetchStream(url) : new EventSource(url))
