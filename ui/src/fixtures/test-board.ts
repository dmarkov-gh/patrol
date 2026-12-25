import type { AreaCard, Board, StewardView } from '../lib/types'

type Over = Omit<Partial<Board>, 'steward'> & { steward?: Partial<StewardView> }

// The leaders' nicks of a test board, placeholders; the registry holds them.
export const TEST_NICKS = { steward: 'Stewnick', foreman: 'Foreknick', inspector: 'Inspnick' }

const leaderRole = (key: keyof typeof TEST_NICKS, label: string, critter: string) => ({
  key,
  label,
  name: TEST_NICKS[key],
  critter,
  verb: 'working',
})

// An idle board; tests override the fields they read.
export function testBoard({ steward, ...rest }: Over = {}): Board {
  const card = {
    role: 'steward',
    name: TEST_NICKS.steward,
    state: 'idle',
    tone: 'idle',
    intake: true,
    held: false,
    slots: 0,
    used: 0,
    busy: 0,
    cards: [],
    issues: [],
    working: 0,
    asking: 0,
    debriefs: 0,
    ...steward,
  }
  const b = {
    token: 't',
    boot: 'b',
    state: 'idle',
    tone: 'idle',
    version: 'test',
    context_save: 70,
    shell: 'zsh',
    chatter: [
      'session.busy',
      'session.idle',
      'say.queued',
      'say.delivered',
      'say.read',
      'say.failed',
      'say.answered',
      'say.closed',
      'call.allowed',
      'call.passed',
      'call.answered',
    ],
    instructions: [],
    repos: [],
    repo_facts: [],
    instruction_use: [],
    instruction_targets: [],
    alerts: [],
    causes: [],
    jobs: [],
    groups: [],
    open_epics: [],
    chats: [],
    research: [],
    sessions: [],
    mrs: [],
    releases: [],
    rollouts: [],
    changes: [],
    moves: [],
    commands: [],
    team: [],
    leaders: [],
    tasks: [],
    rules: [],
    areas: [],
    accounts: [],
    features: [],
    routes: ['*'],
    security: { at: '', ok: 0, failed: 0, global: 0, results: [] },
    registry: {
      roles: [
        leaderRole('steward', 'Steward', 'steward'),
        leaderRole('foreman', 'Foreman', 'pelican'),
        leaderRole('inspector', 'Inspector', 'chameleon'),
      ],
      steps: [],
      stages: [],
      routes: [],
      moved: { oldsteward: 'issues', oldforeman: 'tasks', oldinspector: 'reviews' },
    },
    ...rest,
    steward: card,
  }
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  return b as unknown as Board
}

// An idle agent with one job; tests override what they read. Its banter window is 20, its talk what the lists hold.
export function testArea(agent = 'guard', over: Partial<AreaCard> = {}): AreaCard {
  const talk = (over.messages ?? []).length + (over.runs ?? []).length + (over.sent ?? []).length
  return {
    area: {
      agent,
      name: agent.toUpperCase(),
      title: agent[0].toUpperCase() + agent.slice(1),
      critter: { kind: 'duty', name: 'security' },
      topics: ['security', 'secrets'],
      scope: 'patrol',
      paths: [],
      panels: [],
    },
    profile: 'patrol',
    every: '1d',
    deep_every: '7d',
    window: 20,
    talk,
    ...over,
  }
}
