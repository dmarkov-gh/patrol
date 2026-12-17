import { RefreshCw } from 'lucide-react'
import { useEffect, useState } from 'react'

import {
  DiffView,
  errorText,
  getIssueDiff,
  openWideAt,
  patchFiles,
  ProposalMark,
  proposalDiff,
  Section,
  useFold,
  usePanel,
} from '../../sdk'

import type { Diff } from '../../sdk'

// The issue's change, proposed files marked: its lane against main in work, its commit once landed; fetched unfolded.
export function IssueDiff({ id, landed, rev }: { id: number; landed?: string; rev?: string }) {
  const panel = usePanel()
  const [open] = useFold('issue-diff')
  const [got, setGot] = useState<{ k: string; diff?: Diff; err?: string } | null>(null)
  const [n, setN] = useState(0)
  const k = [id, landed, rev, n].join('\0')
  useEffect(() => {
    if (!open) return
    let live = true
    getIssueDiff(id)
      .then(diff => live && setGot({ k, diff }))
      .catch((e: unknown) => live && setGot({ k, err: errorText(e) }))
    return () => {
      live = false
    }
  }, [id, open, k])
  const cur = got?.k === k ? got : null
  return (
    <Section
      id="issue-diff"
      title="Changes"
      count={landed ? 'landed ' + landed.slice(0, 8) : undefined}
      right={
        open && (
          <button
            type="button"
            onClick={() => setN(n + 1)}
            title="Reload"
            aria-label="Reload the diff"
            className="flex size-7 cursor-pointer items-center justify-center rounded-lg text-mute hover:bg-hover"
          >
            <RefreshCw className="size-3.5" />
          </button>
        )
      }
    >
      <div className={panel ? 'px-3 py-2.5' : 'px-4 py-3'}>
        {cur?.err && <div className="text-[13px] text-fail">{cur.err}</div>}
        {cur?.diff && <Changes diff={cur.diff} id={id} />}
        {!cur && <div className="shimmer h-4 w-2/3 rounded" />}
      </div>
    </Section>
  )
}

// The diff with each proposed file marked under its name; a row whose file the patch lacks stands above it.
function Changes({ diff, id }: { diff: Diff; id: number }) {
  const onFile = () => openWideAt(['issues', 'issue', String(id)], 'issue-diff')
  const rows = diff.proposed ?? []
  const inPatch = new Set(patchFiles(diff.patch).map(f => f.path))
  const apart = rows.filter(p => !inPatch.has(p.file ?? p.path))
  return (
    <div className="flex flex-col gap-2">
      {apart.map(p =>
        p.patch ? (
          <DiffView key={p.id} bare fold diff={proposalDiff(p)} mark={() => <ProposalMark p={p} />} onFile={onFile} />
        ) : (
          <div key={p.id} className="flex min-w-0 flex-col gap-0.5">
            <span className="min-w-0 truncate font-mono text-[11.5px] text-mute" title={p.path}>
              {p.path}
            </span>
            <ProposalMark p={p} />
          </div>
        ),
      )}
      <DiffView
        diff={diff}
        fold
        onFile={onFile}
        mark={path => {
          const p = rows.find(r => r.file === path)
          return p && <ProposalMark p={p} />
        }}
      />
    </div>
  )
}
