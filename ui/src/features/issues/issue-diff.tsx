import {
  DiffSection,
  DiffView,
  fullPhone,
  getIssueDiff,
  openWideAt,
  patchFiles,
  ProposalMark,
  proposalDiff,
} from '../../sdk'

import type { Diff } from '../../sdk'

type IssueDiffProps = {
  id: number
  landed?: string
  rev?: string
  bare?: boolean // no fold around it: a desk's diff tab, read at once
  stepped?: boolean // its files are stops of the desk's file keys
  slot?: HTMLElement | null // where a bare one draws its reload button
}

// The issue's change, proposed files marked: its lane against main in work, its commit once landed; fetched unfolded.
export function IssueDiff({ id, landed, rev, bare, stepped, slot }: IssueDiffProps) {
  return (
    <DiffSection
      id="issue-diff"
      title="Changes"
      count={landed ? 'landed ' + landed.slice(0, 8) : undefined}
      k={[id, landed, rev].join('\0')}
      read={() => getIssueDiff(id)}
      bare={bare}
      slot={slot}
    >
      {diff => <Changes diff={diff} id={id} stepped={stepped} />}
    </DiffSection>
  )
}

// The diff with each proposed file marked under its name; a row whose file the patch lacks stands above it.
function Changes({ diff, id, stepped }: { diff: Diff; id: number; stepped?: boolean }) {
  const onFile = fullPhone() ? undefined : () => openWideAt(['issues', 'issue', String(id)], 'issue-diff')
  const rows = diff.proposed ?? []
  const inPatch = new Set(patchFiles(diff.patch).map(f => f.path))
  const apart = rows.filter(p => !inPatch.has(p.file ?? p.path))
  return (
    <div className="flex flex-col gap-2">
      {apart.map(p =>
        p.patch ? (
          <DiffView
            key={p.id}
            bare
            fold
            stepped={stepped}
            diff={proposalDiff(p)}
            mark={() => <ProposalMark p={p} />}
            onFile={onFile}
          />
        ) : (
          <div key={p.id} className="flex min-w-0 flex-col gap-0.5">
            <span className="min-w-0 truncate font-mono text-meta text-mute" title={p.path}>
              {p.path}
            </span>
            <ProposalMark p={p} />
          </div>
        ),
      )}
      <DiffView
        diff={diff}
        fold={!stepped}
        stepped={stepped}
        onFile={onFile}
        mark={path => {
          const p = rows.find(r => r.file === path)
          return p && <ProposalMark p={p} />
        }}
      />
    </div>
  )
}
