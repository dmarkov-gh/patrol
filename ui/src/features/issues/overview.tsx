import { IssueForm, LeaderPage, STEWARD, useBefore, usePersistent, useQueue } from '../../sdk'
import { Hero } from './hero'
import { BOARD_PREFIX, KindFilter, useKinds, useStewardGroups } from './board'
import { PullRequests } from './issues'

type Form = 'issue'

function FormNode({ form, onClose }: { form: Form | null; onClose: () => void }) {
  if (!form) return null
  return <IssueForm onClose={onClose} />
}

export function Overview() {
  const { asking, applying, working } = useQueue()
  const [kinds] = useKinds()
  const before = useBefore()
  const groups = useStewardGroups(kinds)
  const [form, setForm] = usePersistent<Form | null>('draft:issue:open', null)
  const close = () => setForm(null)
  return (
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
          formNode={<FormNode form={form} onClose={close} />}
        />
      }
      between={<PullRequests />}
    >
      <PullRequests />
    </LeaderPage>
  )
}
