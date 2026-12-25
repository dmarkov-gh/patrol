import designer from '../../../.claude/agents/designer.md?raw'
import design from '../../../docs/ui/design.md?raw'
import ux from '../../../docs/ui/ux.md?raw'
import { useAnchorFlash } from '../app/hooks'
import { useAnchor } from '../lib/route'
import { Md } from '../ui/chat'
import { Section } from '../ui/section'
import { DesignRules } from './design-rules'

import type { RuleCite } from '../api/tracker'

const noFront = (md: string) => md.replace(/^---\n[\s\S]*?\n---\n/, '').trim()

const noOwner = (md: string): string => md.replace(/^Owner:.*\n+/, '')

const pageFiles = import.meta.glob<string>('../../../docs/ui/pages/*.md', {
  query: '?raw',
  import: 'default',
  eager: true,
})

const designParts = noOwner(design).split(/^(?=## )/m)
const isPages = (part: string) => part.startsWith('## Pages\n')
const designRules = designParts.filter(p => !isPages(p)).join('')

// design.md's Pages section leads the page files, whose `#` titles drop to `##` to get rule anchors.
const pageRules = [
  ...designParts.filter(isPages),
  ...Object.keys(pageFiles)
    .sort()
    .map(k => noOwner(pageFiles[k]).replace(/^# /, '## ')),
].join('\n\n')

function Doc({ id, title, md, anchors }: { id: string; title: string; md: string; anchors?: boolean }) {
  return (
    <Section id={'st-area-' + id} title={title} fixed className="max-w-[60rem]">
      <Md anchors={anchors} className="px-3 py-2.5 text-body">
        {md}
      </Md>
    </Section>
  )
}

// The Design tab of the designer's member page; it flashes a rule anchor itself, once its headings are drawn.
export function DesignDocs({ cites }: { cites: RuleCite[] }) {
  useAnchorFlash(undefined, useAnchor().startsWith('rule-'))
  return (
    <>
      <DesignRules cites={cites} />
      <Doc id="rules" title="Design rules" md={designRules} anchors />
      <Doc id="pages" title="Page rules" md={pageRules} anchors />
      <Doc id="ux" title="UX rules" md={noOwner(ux)} />
      <Doc id="agent" title="Designer agent" md={noFront(designer)} />
    </>
  )
}
