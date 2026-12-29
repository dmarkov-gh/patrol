import { Loader2 } from 'lucide-react'
import { useEffect, useState } from 'react'

import { fileBlob } from '../lib/api'
import { errorText } from '../lib/error'

type Shown = { image: string } | { text: string }

// One patrol file as its own page: a picture, or its text, never drawn as HTML.
export function RawFile({ path }: { path: string }) {
  const [shown, setShown] = useState<Shown | null>(null)
  useEffect(() => {
    const ac = new AbortController()
    let object = ''
    const show = (s: Shown) => {
      if (!ac.signal.aborted) setShown(s)
    }
    const read = async () => {
      const b = await fileBlob(path, ac.signal)
      if (!b.type.startsWith('image/')) {
        show({ text: await b.text() })
        return
      }
      if (ac.signal.aborted) return
      object = URL.createObjectURL(b)
      show({ image: object })
    }
    read().catch((e: unknown) => show({ text: errorText(e) }))
    return () => {
      ac.abort()
      if (object) URL.revokeObjectURL(object)
    }
  }, [path])
  if (!shown)
    return (
      <div role="status" aria-label="Loading the file" className="flex min-h-screen">
        <Loader2 className="m-auto size-5 animate-spin text-mute" />
      </div>
    )
  if ('image' in shown) return <img src={shown.image} alt={path} className="m-auto max-w-full" />
  return <pre className="p-3 font-mono text-12 break-words whitespace-pre-wrap">{shown.text}</pre>
}
