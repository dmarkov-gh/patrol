import type { Section } from './types'

export const CONTROLS: Section[] = [
  {
    id: 'actions',
    title: 'Actions',
    items: [
      {
        name: 'Cmd',
        note: 'sm h-7 · md h-8 · one box in every phase; a failed command’s reason shows as a CommandErrors alert',
        covers: ['CommandErrors', 'ServerCmd'],
      },
      { name: 'Cmd · solid', note: 'one solid primary per row at most' },
      { name: 'Cmd · tone you', note: 'the second press keeps the action’s tone; untoned: you when safe, else fail' },
      {
        name: 'Cmd · frozen step',
        note: 'a held item or part: a Frozen line with the step it waits to start, text only; its task or item has the run control',
      },
      {
        name: 'Cmd · run control',
        note: 'an issue’s, review’s or task’s run as one icon, ■ while it runs and ▶ while held; a click opens Stop or Start and Auto (∞, the intake decides) over it, Esc and a click outside close it',
        covers: ['RunControl', 'RunToggle'],
      },
      {
        name: 'Menu',
        note: 'the more-menu; Ellipsis only here; Actions draws the buttons of one action list and a ⋯ that lists them first',
        covers: ['Actions'],
      },
      { name: 'ModeToggle', note: 'a view switch, one icon per mode' },
      {
        name: 'TabStrip',
        note: 'a detail page’s one-line tab strip: label, count, tone; fades only on the hiding edge; arrows, Home, End',
      },
      { name: 'Switch', note: 'an on/off setting: label, then the track; accent while on', covers: ['SwitchButton'] },
      { name: 'OpenBtn', note: 'an external link as an icon button; its row stays on the page' },
      {
        name: 'OpenLivePage',
        note: 'an issue’s live page: a link in a new tab while it is up, a start while it is down or failed, busy while it starts, its reason in the tip; an icon alone in the Bridge record; none without a live page, on a phone or in the read-only view',
        covers: ['LivePageButton'],
      },
    ],
  },
  {
    id: 'hints',
    title: 'Hints and inputs',
    items: [
      { name: 'Tip', note: 'the page layer for every title', covers: ['Tips'] },
      { name: 'Composer', note: 'a note with files; ⌘↵ sends; locked it shows the reason' },
      {
        name: 'PlannerQuestion',
        note: 'the planner’s question: a Cmd per option, the answer field on its own line, Send and the planner state below; Write… in the menu; every control inert with the reason while the research chat is open; the desk’s question menu (DeskMenu with a body: the whole question over its options by letter) and Lookout’s AskSheet open on a click',
        covers: ['AskSheet'],
      },
      {
        name: 'CommandBlock',
        note: 'a command to run: one raised mono block holding the cd and the command in the configured shell, wrapping, with a Copy button that writes exactly that text',
      },
      {
        name: 'Blocks',
        note: 'a message body as its blocks: text as markdown, refs as links, facts as key/value, commands with Copy, the meta footer on one line, its text cut from the tail, with the files as one +N files chip and a popover; QuestionAnswer is a question’s options and its text field, a reply option and Send inert until text is typed',
        covers: ['QuestionAnswer'],
      },
      {
        name: 'AgentAsk',
        note: 'an agent’s ask: CommandBlock, then Done, Refuse and the AskReply field below them everywhere, the menu included; an issue’s ask shows #id and its step above the same block; your open approval takes one field over outline Approve, Rework and Wontfix, the last two inert while it is empty; a decision takes a button per option, the agent’s pick marked with a word, then Refuse and the field, with no Done; an ask about the page shows its URL as a link or its shots as thumbnails above the command',
      },
      {
        name: 'AskReply',
        note: 'the one-line reply field of an ask: Send and Enter post `area-ask ID reply`, the draft lives in localStorage and clears after a send, clicks and keys stay inside a menu row; a decision’s option buttons stand above it, a long label over several lines, and typed text goes along with the option pressed; near 8000 characters a count shows, and past it the buttons that post the text are inert',
      },
      {
        name: 'ChatLaunch',
        note: 'the one way to start a chat: a minimal button whose popover has segmented Mode and Browser, two Model and Effort selects (segments in Bridge), a segmented Conversation choice when an old conversation exists (Continue at every open, Fresh opens a new one), a Starts with block (model with its floor and ceiling, a Fresh start line without an old conversation, MCP, skills in full, context files) and a Cancel / Start footer; ChatLaunchPanel is that body on its own, drawn in place of the button with `inline`, as in New chat; Segments is one choice of a few, FormKeys the keys of a form in Bridge with the line under it that names them',
        covers: ['ChatLaunchPanel', 'FormKeys', 'Segments'],
      },
      {
        name: 'ChatOpen',
        note: 'a task’s research chat: a ChatLaunch with a browser choice, inert while the planner runs; Focus and Close while open',
      },
      {
        name: 'CostChip',
        note: 'a head’s usage as one chip of tokens and minutes; hover, click or Enter opens a panel of labelled values with a hint each: tokens, active time, rounds, asks with their wait (an open ask’s still grows), expert calls; none without usage',
        covers: ['CostPanel'],
      },
      {
        name: 'OutcomeToast',
        note: 'a failed command’s toast body: the command and its target, a link for an issue, task or MR; the error cut to one line, Show all opening it whole in a scrolling box',
      },
    ],
  },
  {
    id: 'marks',
    title: 'Marks',
    items: [
      { name: 'Dot', note: 'a state dot; pulse = running' },
      { name: 'Nav marks', note: 'count badge top-right, intake dot bottom-right' },
      { name: 'TypeIcon', note: 'what a row is, tinted by state' },
      { name: 'Tag', note: 'a chip, in a tone or mute' },
      {
        name: 'Age',
        note: 'now · 5m · 3h · 2d, full date in the tip; Until counts down, RowAge falls back to the server’s text',
        covers: ['Until', 'RowAge'],
      },
      {
        name: 'CtxMark',
        note: 'context near the limit: a triangle; planner near the clear: an hourglass',
      },
      { name: 'ActLine', note: 'a command’s state under its row; done only when kept' },
      { name: 'WideMark', note: 'a page that opens in Bridge' },
      { name: 'Kbd', note: 'a key hint' },
      { name: 'Ring', note: 'a share of a limit; fail past it, muted when only reported' },
    ],
  },
  {
    id: 'containers',
    title: 'Containers',
    items: [
      { name: 'Section', note: 'folded card; fixed on a sub-page' },
      {
        name: 'MoveBlock',
        note: 'a detail page’s your-move block: the you ring, the author line, an indented body; bare inside a frame the page owns',
        covers: ['MoveFrame'],
      },
      {
        name: 'Banter',
        note: 'a detail page’s last section: the one Composer on top, the newest window of rows first, a loading line, an error line or the empty text; ShowMore is the Show more M under a windowed list',
        covers: ['ShowMore'],
      },
      {
        name: 'Widget',
        note: 'a wide card, 15.5rem high; Pane takes its content’s height',
        covers: ['WRow', 'CardHead', 'Pane', 'WideGrid'],
      },
      {
        name: 'FullCard',
        note: 'a wide card’s open icon and See all link, and its own page: PageHead, a Skeleton before its request answers, the card in full mode',
        covers: ['FullPage', 'OpenLink', 'CollapseLink', 'SeeAll', 'DeskSkeleton', 'PageSkeleton'],
      },
      {
        name: 'NextBlock',
        note: 'a task’s Next checklist: open, rollout armed, closing as done or dropped, held by the planner, closed items shown by the head icon; open Next items of a done task under an inert Release with their count, of a task closed in Jira with no Release',
        covers: ['OpenItem', 'ClosedItem'],
      },
      {
        name: 'PageHead',
        note: 'a page’s head, two modes: flat, with back, crumbs, title and buttons on line 1 and meta chips on line 2; stacked, with crumbs, lead and buttons on line 1, the whole title on line 2 and meta chips on line 3',
        covers: ['HeadChips', 'PageTop', 'PageBody'],
      },
      {
        name: 'ItemHead',
        note: 'an item page’s four-line head: crumbs and buttons with ⋯ last, the whole title, one nowrap line of chips (the kept ones stay, the rest go into the info popover at the line’s end with the totals), the stepper with its facts',
        covers: ['ChipLine', 'InfoChip'],
      },
      {
        name: 'TextBlock',
        note: 'one of an item’s texts as a banter row at its time: Filed, Groom vN, Spec, Plan vN with its changes since the version before (older ones folded to the head line), Draft, MR, Patch note, a review’s MR description, Summary, Posted and Verdict; TextLinks, the line of links under the head',
        covers: ['GroomBody', 'GroomChangeList', 'PlanBody', 'SpecBody', 'TextLinks'],
      },
      { name: 'Empty', note: 'an empty list' },
      { name: 'Fold', note: 'a long text clipped by height: Show all / Show less' },
      {
        name: 'RecordLink',
        note: 'a reference to a record: its id in mono, the kind muted beside a letter id and said once in a word id (`item 63`); Peek with state and age or a custom `card` (RecordPeek reads a record on open, RecordPeekCard draws its key fields and link counts), above a row target, struck when the record is gone',
        covers: ['RecordPeek', 'RecordPeekCard'],
      },
      {
        name: 'Fields',
        note: 'every field of a record, folded: refs as RecordLink, times as ages, JSON folded with Copy, empty ones behind Show empty N',
      },
      {
        name: 'LabelRow',
        note: 'a muted fixed-width label beside its value, which wraps; the caller gives the padding, text size and border',
      },
      {
        name: 'RecordLinks',
        note: 'the references a record holds and the rows that reference it, by table and column, Show more N reading the rest',
      },
      {
        name: 'Timeline',
        note: 'an entity’s history: pages, live events, chatter off; each event one banter line with its deliveries, Chatter an icon toggle',
      },
      {
        name: 'ListDetail',
        note: 'a record list with its record beside it: the list full width until a row is picked, then a 34rem list column and the record on the right in Bridge; the picked row has a left accent, ↑/↓ move and Esc clears the pick, the pick is the hash anchor, a record gone from the list shows deleted; in a desk both columns scroll inside its record, the keys are the desk’s, Esc closes the record onto its row and the pick is written on the list’s own address; Lookout draws the list only',
        covers: ['PickHint', 'PaneHead', 'RecordDeleted', 'RecordPane'],
      },
      {
        name: 'RemoteChats',
        note: 'a paired phone’s running chats with Remote Control, each with its link into claude.ai/code; pick and the name until the id is known; a collapsed count row that opens the list',
      },
    ],
  },
  {
    id: 'documents',
    title: 'Documents',
    items: [
      {
        name: 'Viewer',
        note: 'an overlay over attachments: step or swipe, zoom an image, Esc closes; shots of one view switch variants, stand side by side and pick a view and width',
      },
      {
        name: 'DiffView',
        note: 'a branch’s diff at full width: a file tree beside the cards, bare inside a row, a file list in Lookout, DiffPane in Bridge',
        covers: ['DiffPane', 'Counts', 'FileTree'],
      },
      {
        name: 'FileList',
        note: 'a message’s files: pairs of shots, thumbnails, names, one sending',
        covers: ['FileImg'],
      },
      { name: 'UploadThumbs', note: 'the files a form will send, each with a remove button' },
      { name: 'Md', note: 'markdown: headings, lists, links and a code block with Copy' },
      {
        name: 'ScrollFade',
        note: 'a fade over the edge a scroll area has more behind',
        covers: ['TopFade', 'BottomFade'],
      },
    ],
  },
]
