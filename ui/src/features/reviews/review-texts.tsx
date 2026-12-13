import clsx from 'clsx'

import { Fold, href, Md, mrRef, textAnchor, TextBlock, useBefore, useItemDocs, useRoute } from '../../sdk'

import type { DocVersion, ItemView, ReviewDetail, TextRow as Row } from '../../sdk'

const HEADING = /^#+\s*What it changes\s*\n+/i

const FINDINGS_ANCHOR = 'review-findings'

const Dot = ({ tone }: { tone: 'accent' | 'done' }) => (
  <span className={clsx('size-2 rounded-full', tone === 'done' ? 'bg-done' : 'bg-accent')} aria-hidden />
)

const revOf = (doc: unknown) => (doc === undefined ? '' : JSON.stringify(doc))

function FindingsLink({ findings }: { findings: ReviewDetail['findings'] }) {
  const route = useRoute()
  if (!findings.length) return null
  const blockers = findings.filter(f => f.severity === 'blocker').length
  const text = [
    `${findings.length} ${findings.length === 1 ? 'finding' : 'findings'}`,
    blockers > 0 && `${blockers} blocker`,
  ]
  return (
    <a href={href(...route) + '#' + FINDINGS_ANCHOR} className="text-[12px] text-accent hover:underline">
      {text.filter(Boolean).join(' · ')}
    </a>
  )
}

// The review's MR description versions, summaries, posted comments and verdicts as banter rows at their time, and a
// link to the latest of each. `fixedDocs` stands in for the fetched description versions.
export function useReviewTexts(
  c: ItemView | undefined,
  data: ReviewDetail | undefined,
  panel: boolean,
  fixedDocs?: DocVersion[],
) {
  const before = useBefore()
  const id = c?.id ?? 0
  const got = useItemDocs(id, 'description', before || fixedDocs || !c ? '' : revOf(c.docs?.description))
  const rows: Row[] = []
  const links: { label: string; anchor: string }[] = []
  if (!c) return { rows, links, pending: false }
  const pending = !before && !fixedDocs && !!c.docs?.description && !got.docs && !got.err
  const steps = c.steps ?? []
  const ended = steps.filter(s => !!s.ended)
  const descriptions = (fixedDocs ?? got.docs ?? []).filter(d => typeof d.body === 'string' && d.body.trim() !== '')
  descriptions.forEach((doc, n) => {
    const last = n === descriptions.length - 1
    if (last) links.push({ label: 'MR description', anchor: textAnchor('description', doc.version) })
    rows.push({
      ts: doc.at,
      anchor: textAnchor('description', doc.version),
      node: (
        <TextBlock
          key={'description' + doc.version}
          kind="description"
          version={doc.version}
          slot={<Dot tone="accent" />}
          label="MR description"
          meta={doc.version > 1 ? 'v' + doc.version : undefined}
          at={doc.at}
          folded={!last}
          panel={panel}
        >
          <Fold>
            <Md className="max-w-[60rem] text-[12.5px]">{String(doc.body)}</Md>
          </Fold>
        </TextBlock>
      ),
    })
  })
  const reports = steps
    .filter(s => s.step === 'review' && !!s.ended && !!s.output.report)
    .map(s => ({ at: s.ended ?? s.started, text: s.output.report ?? '' }))
  if (!reports.length && data?.summary) reports.push({ at: c.updated, text: data.summary })
  reports.forEach((r, n) => {
    const version = n + 1
    const last = n === reports.length - 1
    if (last) links.push({ label: 'Summary', anchor: textAnchor('summary', version) })
    rows.push({
      ts: r.at,
      anchor: textAnchor('summary', version),
      node: (
        <TextBlock
          key={'summary' + version}
          kind="summary"
          version={version}
          slot={<Dot tone="accent" />}
          label="Summary"
          meta={version > 1 ? 'v' + version : undefined}
          at={r.at}
          folded={!last}
          panel={panel}
        >
          <Fold>
            <Md className="max-w-[60rem] text-[12.5px]">{r.text.replace(HEADING, '')}</Md>
          </Fold>
          {last && data && <FindingsLink findings={data.findings} />}
        </TextBlock>
      ),
    })
  })
  const posted = (data?.findings ?? []).filter(f => f.posted)
  const lastStep = ended.at(-1)
  if (posted.length > 0) {
    const at = steps.findLast(s => s.step === 'post' && !!s.ended)?.ended ?? lastStep?.ended ?? c.updated
    links.push({ label: 'Posted', anchor: textAnchor('posted') })
    rows.push({
      ts: at,
      anchor: textAnchor('posted'),
      node: (
        <TextBlock key="posted" kind="posted" slot={<Dot tone="done" />} label="Posted" at={at} panel={panel}>
          <p className="text-[12.5px]">
            {posted.length} {posted.length === 1 ? 'comment' : 'comments'} on {mrRef(c)}:{' '}
            <span className="font-mono text-[12px]">{posted.map(f => `${f.path}:${f.line}`).join(', ')}</span>
          </p>
        </TextBlock>
      ),
    })
  }
  const verdicts = [
    data?.verdict && (/approve/i.test(data.verdict) ? 'Approved' : 'Changes requested'),
    data?.user_verdict && 'You: ' + (data.user_verdict === 'approve' ? 'approved' : 'requested changes'),
  ].filter(Boolean)
  if (verdicts.length > 0) {
    const at = lastStep?.ended ?? c.updated
    links.push({ label: 'Verdict', anchor: textAnchor('verdict') })
    rows.push({
      ts: at,
      anchor: textAnchor('verdict'),
      node: (
        <TextBlock key="verdict" kind="verdict" slot={<Dot tone="done" />} label="Verdict" at={at} panel={panel}>
          {verdicts.map(v => (
            <p key={String(v)} className="text-[12.5px]">
              {v}
            </p>
          ))}
        </TextBlock>
      ),
    })
  }
  return { rows, links, pending }
}
