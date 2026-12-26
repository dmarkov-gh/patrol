import type { ReactNode } from 'react'

import clsx from 'clsx'

import {
  Age,
  Dot,
  Empty,
  href,
  kilo,
  Meta,
  plural,
  recordHref,
  Section,
  ShowMore,
  ToneText,
  Until,
  usePanel,
  useShown,
} from '../../sdk'

import type { HuntPackage, HuntRun, HuntView, Tone } from '../../sdk'

const SHOWN = 10
const SECTION = 'max-w-[60rem]'
const LINK = 'text-accent hover:underline'
const RUN_TONE: Record<string, Tone | undefined> = { running: 'work', failed: 'fail' }

const spaced = (n: number) => String(n).replace(/\B(?=(\d{3})+$)/g, '\u00a0')
const linesOf = (n: number) => `${spaced(n)} ${n === 1 ? 'line' : 'lines'}`

const Name = ({ children }: { children: string }) => (
  <span className="min-w-0 font-mono text-title font-medium break-words">{children}</span>
)

const commit = (h: HuntRun) => (
  <span key="commit" className="font-mono">
    {h.head.slice(0, 7)}
  </span>
)

const run = (h: HuntRun) =>
  !!h.run && (
    <span key="run">
      run{' '}
      <a href={recordHref('area_run', h.run)} className={LINK}>
        {h.run}
      </a>
    </span>
  )

const tokens = (h: HuntRun) => !!h.tokens && `${kilo(h.tokens)} tokens`

const Row = ({
  lead,
  title,
  end,
  children,
}: {
  lead?: ReactNode
  title: ReactNode
  end?: ReactNode
  children?: ReactNode
}) => (
  <div className="border-t border-line px-4 py-2 first:border-t-0">
    <div className="flex items-baseline gap-2">
      {lead}
      <div className="flex min-w-0 flex-1 flex-col">{title}</div>
      {end && <span className="flex flex-none flex-wrap justify-end gap-x-2 text-meta text-mute">{end}</span>}
    </div>
    {children && <div className={clsx(!!lead && 'pl-4')}>{children}</div>}
  </div>
)

function Current({ hunt, next }: { hunt: HuntRun; next?: number }) {
  const failed = hunt.state === 'failed'
  return (
    <Row
      title={hunt.packages.map(p => (
        <Name key={p}>{p}</Name>
      ))}
    >
      <Meta
        items={[
          <ToneText key="state" tone={RUN_TONE[hunt.state]}>
            {hunt.state}
          </ToneText>,
          <Age key="age" epoch={hunt.ended || hunt.started || hunt.at} className="text-faint" />,
          !failed && commit(hunt),
          run(hunt),
          failed ? tokens(hunt) : linesOf(hunt.lines),
          failed && (
            <span key="again">
              not counted{next ? ', picked again in ' : ''}
              {!!next && <Until epoch={next} />}
            </span>
          ),
        ]}
      />
    </Row>
  )
}

function Mark({ p }: { p: HuntPackage }) {
  if (p.read >= p.files) return <Dot tone="done" title="all files checked" />
  const half = p.read > 0
  return (
    <span
      title={half ? 'some files checked' : 'not checked'}
      className={clsx(
        'inline-block size-2 flex-none rounded-full border',
        half ? 'border-done bg-linear-to-r from-done from-50% to-transparent to-50%' : 'border-faint',
      )}
    />
  )
}

function Found({ hunt }: { hunt?: HuntRun }) {
  if (!hunt?.issues?.length) return 'clean'
  return hunt.issues.map(id => (
    <a key={id} href={href('issues', 'issue', String(id))} className={LINK}>
      #{id}
    </a>
  ))
}

const Checked = ({ p }: { p: HuntPackage }) => (
  <Row lead={<Mark p={p} />} title={<Name>{p.name}</Name>} end={<Found hunt={p.hunt} />}>
    <Meta
      items={[
        p.read >= p.files ? (
          `all ${plural(p.files, 'file')}`
        ) : (
          <span key="files" className="text-fg">
            {p.read} of {plural(p.files, 'file')}
          </span>
        ),
        ...(p.hunt
          ? [
              <Age key="age" epoch={p.hunt.ended || p.hunt.at} className="text-faint" />,
              commit(p.hunt),
              run(p.hunt),
              tokens(p.hunt),
            ]
          : []),
      ]}
    />
  </Row>
)

/** The mechanic's Bug hunt panel: the open or failed hunt, else when the next is due, and the packages it checked and did not. */
export function HuntPanel({ view }: { view?: HuntView }) {
  const panel = usePanel()
  const checked = useShown(view?.checked ?? [], undefined, SHOWN)
  const unchecked = useShown(view?.unchecked ?? [], undefined, SHOWN)
  if (!view) return <Empty compact={panel}>No hunt yet</Empty>
  const current = view.open ?? (view.last[0]?.state === 'failed' ? view.last[0] : undefined)
  return (
    <>
      <Section id="st-area-hunt" title={current ? 'Hunt' : 'Next hunt'} fixed className={SECTION}>
        {current ? (
          <Current hunt={current} next={view.next} />
        ) : (
          <div className="px-4 py-2 text-body">
            {view.next ? (
              <>
                in <Until epoch={view.next} />
              </>
            ) : (
              'soon'
            )}{' '}
            · up to {linesOf(view.limit)} a week
          </div>
        )}
      </Section>
      <Section id="st-area-hunt-checked" title="Checked" count={view.checked.length} fixed className={SECTION}>
        {checked.shown.map(p => (
          <Checked key={p.name} p={p} />
        ))}
        {!view.checked.length && <Empty compact>No package checked yet</Empty>}
        <ShowMore hidden={checked.hidden} onShow={checked.more} />
      </Section>
      <Section id="st-area-hunt-unchecked" title="Not checked" count={view.unchecked.length} className={SECTION}>
        {unchecked.shown.map(p => (
          <Row key={p.name} lead={<Mark p={p} />} title={<Name>{p.name}</Name>} end={linesOf(p.lines)} />
        ))}
        {!view.unchecked.length && <Empty compact>Every package has been checked</Empty>}
        <ShowMore hidden={unchecked.hidden} onShow={unchecked.more} />
      </Section>
    </>
  )
}
