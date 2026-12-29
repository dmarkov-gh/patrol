import clsx from 'clsx'
import { useEffect, useState, type ComponentProps, type ReactNode } from 'react'

import { fileBlob, isPatrolFile } from '../lib/api'
import { keyed } from '../lib/credential'

// An image that failed: the browser draws its alt text.
const NO_IMAGE = 'data:,'

// An <img> of a patrol file: the browser's own request has no credential, so a page that needs one fetches the bytes.
// `wait` stands in its place meanwhile; without it the image keeps its box, unseen.
export function FileImg({
  src,
  alt,
  className,
  wait,
  ...rest
}: ComponentProps<'img'> & { src: string; wait?: ReactNode }) {
  const fetched = keyed() && isPatrolFile(src)
  const [got, setGot] = useState<{ src: string; object: string } | null>(null)
  useEffect(() => {
    if (!fetched) return
    const ac = new AbortController()
    let object = ''
    fileBlob(src, ac.signal).then(
      b => {
        if (ac.signal.aborted) return
        object = URL.createObjectURL(b)
        setGot({ src, object })
      },
      () => {
        if (!ac.signal.aborted) setGot({ src, object: NO_IMAGE })
      },
    )
    return () => {
      ac.abort()
      if (object) URL.revokeObjectURL(object)
      setGot(null)
    }
  }, [fetched, src])
  const own = got?.src === src ? got.object : undefined
  const pending = fetched && own === undefined
  return (
    <>
      {pending && wait}
      <img
        {...rest}
        src={fetched ? own : src}
        alt={pending ? '' : alt}
        className={clsx(className, pending && (wait ? 'hidden' : 'invisible'))}
      />
    </>
  )
}
