import clsx from 'clsx'
import { Check, Copy, ExternalLink } from 'lucide-react'
import { Children, type ComponentProps, type MouseEvent, type ReactNode, useEffect, useRef, useState } from 'react'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'

import { ruleId } from '../lib/rule'
import { copyToClipboard } from './clipboard'
import { RecordLink } from './record-link'

type MdNode = {
  type: string
  value?: string
  url?: string
  depth?: number
  data?: { hName?: string; hProperties?: { className: string[] } }
  children?: MdNode[]
}

// The runner wraps an ask's fixed phrases in zero-width marks: the opening sentence in LEAD_MARK, a section label in
// TEMPLATE_MARK.
const TEMPLATE_MARK = String.fromCharCode(0x2063)
const LEAD_MARK = String.fromCharCode(0x2064)
const MARKS = TEMPLATE_MARK + LEAD_MARK
const MARKED = `([${MARKS}])([^${MARKS}]*)\\1`
const NOT_TEXT = ['code', 'inlineCode', 'link', 'linkReference']

// A paragraph of one marked phrase becomes a heading (opening sentence depth 2, label depth 3), a marked phrase inside
// a line a span; no mark is left in the text.
const remarkTemplate = () => (tree: MdNode) => {
  const heading = (c: MdNode): MdNode => {
    const only = c.type === 'paragraph' && c.children?.length === 1 ? c.children[0] : undefined
    const m = only?.type === 'text' ? new RegExp(`^${MARKED}$`).exec(only.value ?? '') : null
    if (!m) return c
    const lead = m[1] === LEAD_MARK
    return {
      type: 'heading',
      depth: lead ? 2 : 3,
      data: { hProperties: { className: ['md-template', lead ? 'md-lead' : 'md-label'] } },
      children: [{ type: 'text', value: m[2] }],
    }
  }
  const walk = (n: MdNode) => {
    n.children = n.children?.flatMap(c => {
      if (c.type !== 'text' || !c.value) {
        if (!NOT_TEXT.includes(c.type)) walk(c)
        return [c]
      }
      const out: MdNode[] = []
      const text = (value: string) => {
        value = value.replaceAll(TEMPLATE_MARK, '').replaceAll(LEAD_MARK, '')
        if (value) out.push({ type: 'text', value })
      }
      let at = 0
      for (const m of c.value.matchAll(new RegExp(MARKED, 'g'))) {
        text(c.value.slice(at, m.index))
        out.push({
          type: 'emphasis',
          data: { hName: 'span', hProperties: { className: ['md-template'] } },
          children: [{ type: 'text', value: m[2] }],
        })
        at = m.index + m[0].length
      }
      text(c.value.slice(at))
      return out
    })
  }
  tree.children = tree.children?.map(heading)
  walk(tree)
}

// Each newline a <br>, for files written a finding per line.
const remarkBreaks = () => (tree: MdNode) => {
  const walk = (n: MdNode) => {
    n.children = n.children?.flatMap(c =>
      c.type === 'text' && c.value?.includes('\n')
        ? c.value.split('\n').flatMap((value, i) => [...(i ? [{ type: 'break' }] : []), { type: 'text', value }])
        : (walk(c), [c]),
    )
  }
  walk(tree)
}

export type MessageHref = (id: number) => string | undefined

// A text match of `re` (one capture group) becomes a link when `urlOf` gives a URL; code and links are skipped.
const linkMatches = (re: RegExp, urlOf: (match: string) => string | undefined) => (tree: MdNode) => {
  const walk = (n: MdNode) => {
    n.children = n.children?.flatMap(c => {
      if (c.type !== 'text' || !c.value) {
        if (c.type !== 'link' && c.type !== 'linkReference') walk(c)
        return [c]
      }
      return c.value.split(re).flatMap<MdNode>((value, i) => {
        if (!value) return []
        const url = i % 2 ? urlOf(value) : undefined
        if (url) return [{ type: 'link', url, children: [{ type: 'text', value }] }]
        return [{ type: 'text', value }]
      })
    })
  }
  walk(tree)
}

const remarkIssueLinks = () => linkMatches(/(?<![\w#&/])(#\d+)\b/, m => '#/issues/issue/' + m.slice(1))

const remarkMessageLinks = (messageHref: MessageHref) => () =>
  linkMatches(/(?<![\w#&/])(Q\d+)\b/, m => messageHref(Number(m.slice(1))))

export function useCopied() {
  const [copied, setCopied] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  useEffect(() => () => clearTimeout(timer.current), [])
  const flash = () => {
    setCopied(true)
    clearTimeout(timer.current)
    timer.current = setTimeout(() => setCopied(false), 1500)
  }
  return [copied, flash] as const
}

function CodeBlock({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLPreElement>(null)
  const [copied, flash] = useCopied()
  const Icon = copied ? Check : Copy
  const copy = async (e: MouseEvent) => {
    e.stopPropagation()
    await copyToClipboard((ref.current?.textContent ?? '').replace(/\n$/, ''), flash)
  }
  const label = copied ? 'Copied' : 'Copy'
  return (
    <div className="md-code">
      <pre ref={ref}>{children}</pre>
      <button
        type="button"
        onClick={e => void copy(e)}
        aria-label={label}
        title={label}
        className={clsx(
          'absolute top-2 right-1.5 grid size-6 cursor-pointer place-items-center rounded-md transition-colors duration-150 hover:bg-fg/10 focus-visible:outline-2 focus-visible:outline-accent',
          copied ? 'text-done' : 'text-mute hover:text-fg',
        )}
      >
        <Icon className="size-3.5" />
      </button>
    </div>
  )
}

const plainText = (n: ReactNode) =>
  Children.toArray(n)
    .filter(c => typeof c === 'string')
    .join('')

// Markdown escapes the brackets of an IPv6 host, which makes the URL invalid.
const ipv6Host = (href?: string) => href?.replace(/^(https?:\/\/)%5B([\da-f:]+)%5D/i, '$1[$2]')

// A page link, a `Q<id>` one as a RecordLink; any other link opens in a new tab.
function MdLink({ children, href, ...p }: ComponentProps<'a'>) {
  const text = plainText(children)
  if (href?.startsWith('#/') && /^Q\d+$/.test(text))
    return <RecordLink kind="message" id={Number(text.slice(1))} href={href} bare />
  if (href?.startsWith('#/'))
    return (
      <a {...p} href={href} onClick={e => e.stopPropagation()} className="font-mono text-accent hover:underline">
        {children}
      </a>
    )
  return (
    <a
      {...p}
      href={ipv6Host(href)}
      target="_blank"
      rel="noopener noreferrer"
      onClick={e => e.stopPropagation()}
      className="inline-flex max-w-full items-center gap-1 rounded-md bg-accent/10 px-1.5 align-baseline break-all hover:bg-accent/20"
    >
      {children}
      <ExternalLink className="size-3 flex-none" />
    </a>
  )
}

export function Md({
  children,
  breaks,
  issueLinks,
  messageHref,
  anchors,
  className,
}: {
  children: string
  breaks?: boolean
  issueLinks?: boolean
  messageHref?: MessageHref
  anchors?: boolean // each h2 gets its `ruleId`, so a link can scroll to it
  className?: string
}) {
  return (
    <div className={clsx('md', className)}>
      <Markdown
        remarkPlugins={[
          remarkGfm,
          remarkTemplate,
          ...(breaks ? [remarkBreaks] : []),
          ...(issueLinks ? [remarkIssueLinks] : []),
          ...(messageHref ? [remarkMessageLinks(messageHref)] : []),
        ]}
        components={{
          pre: ({ node: _, children }) => <CodeBlock>{children}</CodeBlock>,
          h2: ({ node: _, children, ...p }) => (
            <h2 {...p} id={anchors && !p.className?.includes('md-template') ? ruleId(plainText(children)) : undefined}>
              {children}
            </h2>
          ),
          a: ({ node: _, ...p }) => <MdLink {...p} />,
        }}
      >
        {children}
      </Markdown>
    </div>
  )
}
