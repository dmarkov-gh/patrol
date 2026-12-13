import {
  Age,
  Dot,
  Empty,
  HeadChips,
  Meta,
  PageHead,
  PTitle,
  RowFrame,
  Section,
  Stamp,
  ToneText,
  useLoadedBoard,
} from '../../sdk'

import type { Security } from '../../sdk'

export const SecurityCount = ({ sec }: { sec: Security }) => (
  <>
    <ToneText tone={sec.failed > 0 ? 'fail' : 'done'}>{sec.failed} failing</ToneText>
    {sec.global > 0 && (
      <>
        <span className="text-mute">{' · '}</span>
        <ToneText tone="you">{sec.global} yours</ToneText>
      </>
    )}
  </>
)

const STATE = { done: 'ok', you: 'yours', fail: 'failing' } as const

function checkTone(r: Security['results'][number]) {
  if (r.ok) return 'done'
  return r.global ? 'you' : 'fail'
}

export function SecurityChecks() {
  const sec = useLoadedBoard().security
  const checks = [...sec.results].sort((x, y) => Number(x.ok) - Number(y.ok))
  const rows = checks.length ? (
    checks.map(r => (
      <RowFrame key={r.id} lead={<Dot tone={checkTone(r)} />}>
        <PTitle>{r.what}</PTitle>
        <Meta
          items={[
            <ToneText key="s" tone={checkTone(r)}>
              {STATE[checkTone(r)]}
            </ToneText>,
            r.area,
            <span key="i" className="font-mono">
              {r.id}
            </span>,
          ]}
        />
        {!r.ok && r.detail && (
          <div className="mt-0.5 text-[11.5px] break-words whitespace-normal text-mute">{r.detail}</div>
        )}
      </RowFrame>
    ))
  ) : (
    <Empty>No run yet; `scripts/patrol security` fills this in.</Empty>
  )
  return (
    <div className="flex min-w-0 flex-col">
      <PageHead
        title="Security"
        meta={
          sec.ts ? (
            <HeadChips
              items={[
                <ToneText key="f" tone={sec.failed > 0 ? 'fail' : 'done'}>
                  {sec.failed} failing
                </ToneText>,
                sec.global > 0 && (
                  <ToneText key="g" tone="you">
                    {sec.global} yours
                  </ToneText>
                ),
                <Stamp key="t">
                  last <Age epoch={sec.ts} />
                </Stamp>,
              ]}
            />
          ) : undefined
        }
      />
      <Section id="st-security" fixed title="Checks" count={checks.length}>
        {rows}
      </Section>
    </div>
  )
}
