import { useEffect, useState } from 'react'

import { errorText, getPhoneIssue, RefusedRead, type PhoneIssue } from '../../sdk'

type Read = { tries: number; issue?: PhoneIssue; gone?: boolean; error?: string }

// The issue, read again whenever `stamp` moves or on `again`; the old answer stays until the new one is here, `reading`
// while `again` waits for it.
export function usePhoneIssue(id: number, stamp: string) {
  const [read, setRead] = useState<Read>({ tries: 0 })
  const [tries, setTries] = useState(0)
  useEffect(() => {
    const ctl = new AbortController()
    getPhoneIssue(id, ctl.signal).then(
      issue => {
        if (!ctl.signal.aborted) setRead({ tries, issue })
      },
      (e: unknown) => {
        if (ctl.signal.aborted) return
        if (e instanceof RefusedRead && e.status === 404) setRead({ tries, gone: true })
        else setRead(was => ({ tries, issue: was.issue, error: errorText(e) }))
      },
    )
    return () => ctl.abort()
  }, [id, stamp, tries])
  return { ...read, reading: read.tries !== tries, again: () => setTries(n => n + 1) }
}
