import { useAvailable } from '../lib/store'
import { DeskDialog } from '../ui/desk'
import { MergeTagBody, useMergeTag } from './merge-tag'

import type { MRRow } from '../lib/types'

// The Merge & tag window of a desk, where no button holds it.
export function MergeTagDialog({ m, onClose }: { m: MRRow; onClose: () => void }) {
  const can = useAvailable()
  const { value, setValue, proposals, busy, send } = useMergeTag(m)
  return (
    <DeskDialog label="Merge & tag" onClose={onClose}>
      <div className="p-3">
        <div className="pb-2 text-12h">
          <span className="text-accent">{m.name}</span> {m.title}
        </div>
        <MergeTagBody
          enterConfirms
          next={proposals.next}
          minor={proposals.minor}
          proposed={m.next_tag}
          value={value}
          onValue={setValue}
          onCancel={onClose}
          onConfirm={() => {
            onClose()
            send()
          }}
          busy={!can.ok || busy}
          note={can.ok ? undefined : can.reason}
        />
      </div>
    </DeskDialog>
  )
}
