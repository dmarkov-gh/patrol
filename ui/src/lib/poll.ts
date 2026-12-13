import { useEffect, useEffectEvent, useState } from 'react'

import { errorText } from './error'

type Polled<T> = { key: string; data: T | null; err: string }

// Fetches now and every ms while visible; a new key drops the old answer, `reload` refetches and keeps it.
export function usePoll<T>(key: string, fetcher: (key: string, signal: AbortSignal) => Promise<T>, ms: number) {
  const [res, setRes] = useState<Polled<T>>({ key, data: null, err: '' })
  const [again, setAgain] = useState(0)
  const fetchOnce = useEffectEvent(fetcher)
  useEffect(() => {
    const ctl = new AbortController()
    const load = () =>
      fetchOnce(key, ctl.signal).then(
        data => {
          if (!ctl.signal.aborted) setRes({ key, data, err: '' })
        },
        (e: unknown) => {
          if (ctl.signal.aborted) return
          const err = errorText(e)
          setRes(r => ({ key, data: r.key === key ? r.data : null, err }))
        },
      )
    void load()
    const t = setInterval(() => {
      if (!document.hidden) void load()
    }, ms)
    return () => {
      ctl.abort()
      clearInterval(t)
    }
  }, [key, ms, again])
  const reload = () => setAgain(n => n + 1)
  return { ...(res.key === key ? res : { key, data: null, err: '' }), reload }
}
