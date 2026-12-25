import { DiffSection, DiffView, fullPhone, getReviewDiff, openWideAt } from '../../sdk'

// A bigger patch starts with its files folded on the desk too.
const OPEN_MAX = 60_000

type ReviewDiffProps = {
  id: number
  rev?: string // the reviewed commit
  bare?: boolean // no fold around it: a desk's diff tab, read at once
}

// The MR's change at the reviewed commit, or why it cannot be read; fetched unfolded.
export function ReviewDiff({ id, rev, bare }: ReviewDiffProps) {
  const onFile = fullPhone() ? undefined : () => openWideAt(['reviews', String(id)], 'review-diff')
  return (
    <DiffSection
      id="review-diff"
      title="Diff"
      count={rev ? 'reviewed ' + rev.slice(0, 8) : undefined}
      k={[id, rev].join('\0')}
      read={() => getReviewDiff(id)}
      bare={bare}
    >
      {diff => (
        <div className="flex min-w-0 flex-col gap-2">
          <DiffView diff={diff} fold={!bare || diff.patch.length > OPEN_MAX} stepped={bare} onFile={onFile} />
          {diff.truncated && <p className="text-12h text-mute">Diff cut at the size limit; the MR has all of it.</p>}
        </div>
      )}
    </DiffSection>
  )
}
