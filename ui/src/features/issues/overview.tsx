import { Suspense, type ReactNode } from 'react'

import {
  DeskDialog,
  DeskSkeleton,
  IssueForm,
  LeaderPage,
  STEWARD,
  useBefore,
  usePanel,
  usePersistent,
  useQueue,
} from '../../sdk'
import { Hero } from './hero'
import { BOARD_PREFIX, KindFilter, useKinds, useStewardGroups } from './board'
import { Deputy } from './deputy'
import { PullRequests } from './issues'
import { LazyIssueDesk } from './lazy'

type Form = 'issue'

function FormNode({ form, onClose }: { form: Form | null; onClose: () => void }) {
  if (!form) return null
  return <IssueForm onClose={onClose} />
}

type OverviewProps = {
  q: string
  setQ: (q: string) => void
  path?: ReactNode // an issue as columns in Bridge, in place of the desk
}

export function Overview({ q, setQ, path }: OverviewProps) {
  const { asking, applying, working } = useQueue()
  const [kinds] = useKinds()
  const before = useBefore()
  const groups = useStewardGroups(kinds)
  const [form, setForm] = usePersistent<Form | null>('draft:issue:open', null)
  const close = () => setForm(null)
  const panel = usePanel()
  return (
    <>
      <LeaderPage
        role={STEWARD}
        board={{ prefix: BOARD_PREFIX, groups, right: before ? <KindFilter /> : undefined }}
        hero={
          <Hero
            working={working}
            asking={asking}
            applying={applying}
            form={form}
            onForm={f => setForm(form === f ? null : f)}
            formNode={panel && <FormNode form={form} onClose={close} />}
          />
        }
        desk={<Suspense fallback={<DeskSkeleton />}>{path ?? <LazyIssueDesk q={q} setQ={setQ} />}</Suspense>}
      >
        <PullRequests />
        <Deputy />
      </LeaderPage>
      {!panel && form && (
        <DeskDialog label="New issue" onClose={close}>
          <FormNode form={form} onClose={close} />
        </DeskDialog>
      )}
    </>
  )
}
