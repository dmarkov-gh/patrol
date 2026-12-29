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

import type { Diff, Proposal } from '../../sdk'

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

const fileOf = (p: Proposal) => p.file ?? p.path

// The diff with each proposed file marked under its name; a row whose file the patch lacks stands above it. A config.yml
// read as settings is a file of the diff whose mark, with its own switch to the lines, stands in for them.
function Changes({ diff, id, stepped }: { diff: Diff; id: number; stepped?: boolean }) {
  const onFile = fullPhone() ? undefined : () => openWideAt(['issues', 'issue', String(id)], 'issue-diff')
  const rows = diff.proposed ?? []
  const settings = new Map<string, Proposal>()
  for (const p of rows) if (p.changes && p.patch && !settings.has(fileOf(p))) settings.set(fileOf(p), p)
  const joined = [...settings.values()]
  const patch = [diff.patch, ...joined.map(p => p.patch)].filter(Boolean).join('\n')
  const inPatch = new Set(patchFiles(patch).map(f => f.path))
  const apart = rows.filter(p => (p.changes ? !joined.includes(p) : !inPatch.has(fileOf(p))))
  return (
    <div className="flex flex-col gap-2">
      {apart.map(p =>
        p.patch && !p.changes ? (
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
        diff={{ ...diff, patch }}
        fold={!stepped}
        stepped={stepped}
        onFile={onFile}
        whole={path => settings.has(path)}
        mark={path => {
          const p = settings.get(path) ?? rows.find(r => r.file === path)
          return p && <ProposalMark p={p} />
        }}
      />
    </div>
  )
}
