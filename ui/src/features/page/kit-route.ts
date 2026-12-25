import { pageRoute } from '../../sdk'

// The routes of the UI kit that the app shell resolves before the kit loads; catalog.ts holds the groups themselves and
// kit-route.test.ts keeps both in step.
export const KIT_PAGE = 'ui-kit'
export const KIT_ROUTE = pageRoute(KIT_PAGE)

export const isKit = (route: string[]) => KIT_ROUTE.every((part, i) => route[i] === part)

// The old one-part group ids and the group each names.
export const LEGACY: Record<string, string> = {
  colours: 'colours',
  type: 'type',
  motion: 'motion',
  controls: 'controls',
  rows: 'rows',
  heroes: 'hero-states',
}

export const isGroup = (id?: string) => !!id && id in LEGACY

// [section, slug] of every group, in catalog order.
export const GROUP_PATHS: [string, string][] = [
  ['foundations', 'colours'],
  ['foundations', 'type'],
  ['foundations', 'motion'],
  ['components', 'controls-actions'],
  ['components', 'controls-hints'],
  ['components', 'marks'],
  ['components', 'rows'],
  ['components', 'blocks-containers'],
  ['components', 'blocks-documents'],
  ['components', 'leaders-shared'],
  ['components', 'leaders-issues'],
  ['components', 'leaders-foreman'],
  ['components', 'leaders-reviews'],
  ['components', 'task-scene'],
  ['components', 'task-parts'],
  ['components', 'task-lists'],
  ['components', 'hero-states'],
  ['components', 'hero-critter'],
  ['components', 'hero-layout'],
  ['components', 'hero-spots'],
  ['components', 'hero-acts'],
  ['components', 'hero-long'],
  ['components', 'crew'],
  ['components', 'patrol-widgets'],
  ['components', 'patrol-bodies'],
  ['components', 'patrol-areas'],
  ['components', 'patrol-repos'],
  ['components', 'patrol-instructions-blocks'],
  ['components', 'patrol-pins'],
  ['components', 'team'],
]

// The pages of each split group by its old slug, with the item names each holds.
export const SPLIT_ITEMS: Record<string, [string, string[]][]> = {
  controls: [
    [
      'controls-actions',
      [
        'Cmd',
        'Cmd · solid',
        'Cmd · tone you',
        'Cmd · frozen step',
        'Cmd · run control',
        'Menu',
        'ModeToggle',
        'TabStrip',
        'Switch',
        'OpenBtn',
      ],
    ],
    [
      'controls-hints',
      [
        'Tip',
        'Composer',
        'PlannerQuestion',
        'CommandBlock',
        'Blocks',
        'AgentAsk',
        'AskReply',
        'ChatLaunch',
        'ChatOpen',
        'CostChip',
        'OutcomeToast',
      ],
    ],
  ],
  blocks: [
    [
      'blocks-containers',
      [
        'Section',
        'MoveBlock',
        'Banter',
        'Widget',
        'FullCard',
        'NextBlock',
        'PageHead',
        'ItemHead',
        'TextBlock',
        'Empty',
        'Fold',
        'RecordLink',
        'Fields',
        'RecordLinks',
        'Timeline',
        'ListDetail',
        'RemoteChats',
      ],
    ],
    ['blocks-documents', ['Viewer', 'DiffView', 'FileList', 'UploadThumbs', 'Md', 'ScrollFade']],
  ],
  patrol: [
    [
      'patrol-widgets',
      [
        'GarageWidget',
        'ActivityWidget',
        'EngineWidget',
        'RuntimeWidget',
        'PowerWidget',
        'NoticeAlerts',
        'PatrolBlockPage',
        'PatrolDesk',
      ],
    ],
    [
      'patrol-bodies',
      [
        'PatrolRow',
        'RuntimeReply',
        'Captures',
        'ActivityView',
        'EventsPage',
        'Hold',
        'DeliveryList',
        'DeliveriesBody',
        'SubscriptionList',
        'CheckLine',
        'CheckRuns',
        'FeaturesBody',
        'FeaturePicks',
        'PowerPanel',
        'JobLine',
        'JobRuns',
        'JobRefresh',
        'Disk',
        'Load',
        'Spark',
        'Tables',
        'Cleanup',
        'ConfigModeToggle',
        'ConfigBody',
      ],
    ],
    ['patrol-areas', ['AreaCritter', 'SecurityCount', 'SecurityChecks', 'UsagePanel', 'PatrolSection']],
    ['patrol-repos', ['ReposList', 'RepoCard']],
    ['patrol-instructions-blocks', ['MultiSelect', 'AgentSelect', 'AgentList']],
    [
      'patrol-pins',
      [
        'PinWidget',
        'PinsBlock',
        'PagePins',
        'PinsWidget',
        'PinPeek',
        'SizePicker',
        'PinEditBar',
        'PinCatalog',
        'PinsSkeleton',
      ],
    ],
  ],
  leaders: [
    [
      'leaders-shared',
      [
        'Next spot',
        'LeaderHero',
        'StageLanes',
        'RouteStepper · PartLanes',
        'Leader Board',
        'AskRow',
        'Run spot',
        'You spot',
        'Inbox spot',
        'Talk spot',
        'CISpot',
        'DeploySpot',
        'CommandsSpot',
        'Conversation',
        'LeaderPage',
      ],
    ],
    [
      'leaders-issues',
      [
        'Hero',
        'IssueDesk',
        'Lanes',
        'IssueCard',
        'IssueLine',
        'AskLines',
        'Stepper',
        'IssueActions',
        'ControlsTable',
        'IssueDiff',
        'IssueBus',
        'IssueForm',
        'Board',
      ],
    ],
    ['leaders-foreman', ['Tasks Your move', 'DesignBox', 'RolloutAsk']],
    [
      'leaders-reviews',
      ['ReviewDesk', 'Rules', 'RuleLine', 'Rule form', 'ReviewLine', 'Findings', 'ReviewDiff', 'ReviewPage'],
    ],
  ],
  task: [
    [
      'task-scene',
      [
        'PlannerHero',
        'TaskPage',
        'TaskWide',
        'TaskMove',
        'TaskTitle · Skeleton',
        'Task activity',
        'TaskChains',
        'Files · FileBody',
        'DiffCard',
      ],
    ],
    ['task-parts', ['PartsSection', 'PartCard', 'PartAsks']],
    ['task-lists', ['Desk', 'TaskLists · TaskListsWide', 'ChatsSection · ChatsWide', 'TaskCard', 'NewBox']],
  ],
}

// The page of a split group holding `item`, else its first.
function splitPath(slug?: string, item?: string): [string, string] | undefined {
  const pages = slug === undefined ? undefined : SPLIT_ITEMS[slug]
  const page = pages?.find(([, names]) => item && names.includes(item)) ?? pages?.[0]
  return page && ['components', page[0]]
}

// The group a kit route names: `[section, slug]`, a section alone (its first group) or an old one-part group id; a split group's old name gives the page with `item`.
function pathAt(section?: string, slug?: string, item?: string): [string, string] | undefined {
  if (slug === undefined && section && !(section in LEGACY)) return GROUP_PATHS.find(([s]) => s === section)
  const old = slug === undefined && section ? LEGACY[section] : undefined
  const moved = slug === 'scene' || slug === 'hero' ? 'hero-states' : slug
  const split = splitPath(old ?? (section === 'components' ? moved : undefined), item)
  if (split) return split
  const id = old ?? moved
  return GROUP_PATHS.find(p => p[1] === id && (old !== undefined || p[0] === section))
}

// A kit route made canonical: a known group's own route, else the front page.
export function kitRoute(section?: string, slug?: string, item?: string): string[] {
  const path = section ? pathAt(section, slug, item) : undefined
  return path ? pageRoute(KIT_PAGE, ...path) : KIT_ROUTE
}
