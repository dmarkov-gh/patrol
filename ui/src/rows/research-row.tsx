import { FileText } from 'lucide-react'
import { useState } from 'react'

import { researchUrl } from '../lib/api'
import { ActLine, Age } from '../ui/marks'
import { Viewer } from '../ui/viewer'
import { researchActions } from './items'
import { Meta, RowFrame } from './parts'

import type { ResearchRow } from '../lib/types'

// The report and its notes in the viewer, each file one page.
export function ResearchDoc({ r, onClose }: { r: ResearchRow; onClose: () => void }) {
  const [n, setN] = useState(1)
  const items = r.files.map(f => ({ kind: 'doc' as const, url: researchUrl(r.slug, f), name: f }))
  return <Viewer items={items} n={n} onStep={setN} onClose={onClose} />
}

export function ResearchLine({ r }: { r: ResearchRow }) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <RowFrame
        onOpen={() => setOpen(true)}
        lead={<FileText className="size-3.5 text-mute" />}
        title={r.title}
        acts={researchActions(r)}
      >
        <Meta
          items={[
            <span key="s" className="font-mono">
              {r.slug}
            </span>,
            <Age key="a" epoch={r.at} />,
          ]}
        />
        <ActLine act={r.act} />
      </RowFrame>
      {open && <ResearchDoc r={r} onClose={() => setOpen(false)} />}
    </>
  )
}
