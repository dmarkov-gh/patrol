import { toast } from 'sonner'

import { PAGE_COMMAND_ENTRIES, PHONE_WINDOW_COMMANDS } from '../api/manifest'
import { fixtureLandMoved, fixtureState } from '../fixtures/fixture'
import { confirmOpen, keepConfirm, onTailnet, passkeyState, tailnetToken } from './entry'
import { errorText } from './error'
import { createPasskey, signAction } from './passkey'
import { token, updating } from './store'

import type { Event } from '../api/journal'
import type { CommandArgs, CommandName, EntryPoint } from '../api/manifest'
import type { Page as JobRunPage } from '../api/jobrun'
import type { DocVersion, ItemView } from '../api/tracker'
import type {
  BanterPage,
  CheckRunPage,
  ClaimReply,
  ConfigView,
  Dashboard,
  DeliveryPage,
  DeliveryRow,
  EndedRow,
  IssueReply,
  PairReply,
  PasskeyChallengeReply,
  PasskeyOptionsReply,
  PhoneIssue,
  PhoneRefusedReply,
  PollReply,
  RecordPage,
  RecordView,
  Reply,
  SubscriptionPage,
  SubscriptionRow,
  TableInfo,
  TablePage,
} from '../api/web'
import type { Transport } from './entry'
import type { Diff, ReviewDetail, TaskDetail } from './types'

type Answer = Reply &
  Partial<
    PairReply & ClaimReply & PollReply & PasskeyOptionsReply & PasskeyChallengeReply & IssueReply & PhoneRefusedReply
  > & {
    down?: true
    cancelled?: true
  }
type Unsent = { message: string; detail: string }

const UNSENT = 'patrol:unsent'

export const POST_TIMEOUT_MS = 15_000

let dry = 0

// While held (the UI kit's demos), posts answer ok without going out and data reads never settle.
export function holdDry(): () => void {
  dry++
  let held = true
  return () => {
    if (held) dry--
    held = false
  }
}

export const isDry = () => dry > 0

const MAC_ONLY = 'Act on the Mac for now'
const TAILNET_REFUSED: Answer = { ok: false, flash: MAC_ONLY + '.' }

const REMOTE = '/patrol/api/remote/'
const PASSKEY = REMOTE + 'passkey/'
// What a phone posts on the tailnet entry without its passkey: its pairing, its passkey and forgetting itself. The
// answers to asks, a new issue, a comment and the page commands opened to it are actions, which the passkey signs.
const TAILNET_POSTS = new Set([
  REMOTE + 'claim',
  REMOTE + 'poll',
  REMOTE + 'forget',
  PASSKEY + 'options',
  PASSKEY + 'register',
  PASSKEY + 'challenge',
])
const ASK_PATH = /^\/patrol\/api\/(task\/[^/]+\/)?ask\/\d+$/
const ISSUE_PATH = /^\/patrol\/api\/issue\/(new|\d+\/comment)$/

const COMMAND_ENTRIES = new Map<string, readonly EntryPoint[]>(Object.entries(PAGE_COMMAND_ENTRIES))

const tailnetCommand = (cmd: string) => !!COMMAND_ENTRIES.get(cmd)?.includes('tailnet')

const tailnetPost = (path: string) =>
  TAILNET_POSTS.has(path) ||
  ASK_PATH.test(path) ||
  ISSUE_PATH.test(path) ||
  tailnetCommand(path.replace(/^\/patrol\//, ''))

// Why this page may not send the command, a local feature's included: a phone sends only those opened to it.
export const phoneWhy = (cmd: string) => (onTailnet() && !tailnetCommand(cmd) ? MAC_ONLY : undefined)

const WINDOW_PATHS = new Set(PHONE_WINDOW_COMMANDS.map(cmd => '/patrol/' + cmd))

type Form = Record<string, string | string[]>

const cancelled = (what: string): Answer => ({ ok: false, flash: 'Face ID was cancelled. ' + what, cancelled: true })
const UNSIGNED = cancelled('Nothing was sent.')
const LAND_MOVED: Answer = {
  ok: false,
  flash: 'The change moved after this screen loaded, so nothing landed.',
  moved: true,
}

async function post(path: string, form: Form, files: File[] = []): Promise<Answer> {
  const tailnet = onTailnet()
  if (tailnet && (files.length > 0 || !tailnetPost(path))) return TAILNET_REFUSED
  if (isDry() || fixtureState() === 'sent') return { ok: true, flash: '' }
  if (updating() && path !== '/patrol/reload' && path !== '/patrol/reset')
    return { ok: false, flash: 'patrol is updating' }
  if (tailnet && !TAILNET_POSTS.has(path)) {
    if (fixtureState() === 'passkey-cancel') return UNSIGNED
    if (fixtureLandMoved() && form.tree) return LAND_MOVED
    if (passkeyState() === 'on' && !fixtureState())
      return WINDOW_PATHS.has(path) && confirmOpen() ? sendInWindow(path, form) : sign(path, form)
  }
  return send(path, form, files)
}

// Sends the action unsigned; patrol may have closed the window meanwhile, which its refusal's header tells.
async function sendInWindow(path: string, form: Form): Promise<Answer> {
  const a = await send(path, form)
  return a.ok || a.down || confirmOpen() ? a : sign(path, form)
}

// The passkey signs the action on patrol's challenge for this path and form. Safari shows Face ID only within the tap,
// so nothing is awaited ahead of the challenge's fetch.
async function sign(path: string, form: Form): Promise<Answer> {
  const a = await send(PASSKEY + 'challenge', { ...form, passkey_path: path })
  if (!a.ok) return a
  const { challenge = '', rp = '', credential = '' } = a
  return withPasskey(
    () => signAction({ challenge, rp, credential }),
    proof => send(path, { ...form, ...proof }),
    UNSIGNED,
  )
}

async function withPasskey(
  prompt: () => Promise<Record<string, string> | null>,
  go: (fields: Record<string, string>) => Promise<Answer>,
  none: Answer,
): Promise<Answer> {
  let fields
  try {
    fields = await prompt()
  } catch (e) {
    return { ok: false, flash: 'the passkey failed: ' + errorText(e) }
  }
  return fields ? go(fields) : none
}

async function send(path: string, form: Form, files: File[] = []): Promise<Answer> {
  try {
    const fields = Object.entries({ t: onTailnet() ? tailnetToken() : token(), ...form }).flatMap(([k, v]) =>
      (Array.isArray(v) ? v : [v]).map((x): [string, string] => [k, x]),
    )
    const body = files.length ? new FormData() : new URLSearchParams(fields)
    if (body instanceof FormData) {
      for (const [k, v] of fields) body.append(k, v)
      for (const f of files) body.append(f.type.startsWith('image/') ? 'image' : 'doc', f)
    }
    const r = await fetch(path, {
      method: 'POST',
      body,
      headers: { Accept: 'application/json' },
      signal: AbortSignal.timeout(POST_TIMEOUT_MS),
    })
    const left = r.headers?.get('Patrol-Confirm')
    if (left) keepConfirm(Number(left))
    return await r.json().catch(() => ({ ok: false, flash: r.status + ' ' + r.statusText }))
  } catch (e) {
    return { ok: false, flash: 'patrol not answering: ' + errorText(e), down: true }
  }
}

function readUnsent(): Unsent[] {
  try {
    const list: unknown = JSON.parse(sessionStorage.getItem(UNSENT) ?? '[]')
    return Array.isArray(list) ? list : []
  } catch {
    return []
  }
}

export const unsentCount = () => readUnsent().length

function writeUnsent(list: Unsent[]) {
  try {
    if (list.length) sessionStorage.setItem(UNSENT, JSON.stringify(list))
    else sessionStorage.removeItem(UNSENT)
  } catch {
    /* storage is full or blocked: the report is dropped */
  }
}

// A press that never reached patrol waits in sessionStorage to be reported as a page error after the reconnect; a
// phone's leaves nothing.
function holdUnsent(path: string, a: Answer) {
  if (!a.down || onTailnet()) return
  const message = 'patrol not answering: ' + path
  const list = readUnsent()
  if (list.some(u => u.message === message)) return
  writeUnsent([...list, { message, detail: a.flash + ' at ' + new Date().toISOString() }])
}

let flushing = false

// Sends the held presses as page errors; one that fails again stays for the next reconnect.
export async function flushUnsent(): Promise<void> {
  if (flushing || updating() || isDry() || onTailnet()) return
  flushing = true
  try {
    const sent = new Set<string>()
    for (const u of readUnsent()) {
      const a = await post('/patrol/api/page-error', u)
      if (!a.down) sent.add(u.message)
    }
    writeUnsent(readUnsent().filter(u => !sent.has(u.message)))
  } finally {
    flushing = false
  }
}

const sent = new Set<string>()

// This tab posted the command that got id: only its own failed outcomes toast here.
export const sentByMe = (id: string) => sent.has(id)

const commandForm = (args?: object) => ({ args: JSON.stringify(args ?? {}) })

const askPath = (ask: number) => '/patrol/api/ask/' + ask
const taskAskPath = (task: string, ask: number) => '/patrol/api/task/' + encodeURIComponent(task) + '/ask/' + ask

// run sends one page command; its progress shows on the row patrol publishes it under and a failure as its outcome, so
// only a refusal toasts here.
export const run = <C extends CommandName>(cmd: C, args?: CommandArgs[C]) => runNamed(cmd, args)

// run for a command patrol names as data, a local feature's included: the server checks the name and its args.
export async function runNamed(cmd: string, args?: object) {
  const path = '/patrol/' + encodeURIComponent(cmd)
  const a = await post(path, commandForm(args))
  if (a.id) sent.add(a.id)
  if (!a.ok) toast.error(a.flash)
  holdUnsent(path, a)
  return a.ok
}

// How patrol took a pocket card's send: a refusal goes to the card, never to a toast. `id` names a command's outcome;
// `cancelled` says the user dismissed Face ID, so nothing went out, `moved` that what the phone showed is no longer so;
// `issue` is the one a sendIssue filed.
export type Sent = Pick<Answer, 'ok' | 'flash' | 'id' | 'down' | 'cancelled' | 'issue' | 'moved'>

export async function sendCommand<C extends CommandName>(cmd: C, args: CommandArgs[C]): Promise<Sent> {
  const a = await post('/patrol/' + encodeURIComponent(cmd), commandForm(args))
  if (a.id) sent.add(a.id)
  return a
}

// What an answer is about as the phone showed it, which patrol compares with what stands now.
export type Seen = { shots: string } | { tree: string }

export const sendAnswer = (ask: number, key: string, text: string, seen?: Seen): Promise<Sent> =>
  post(askPath(ask), { key, text, ...seen })

export const sendTaskAnswer = (task: string, ask: number, key: string, text: string): Promise<Sent> =>
  post(taskAskPath(task, ask), { key, text })

const ISSUE_NEW = '/patrol/api/issue/new'
const issueCommentPath = (id: number) => '/patrol/api/issue/' + id + '/comment'

export const sendIssue = (kind: string, text: string): Promise<Sent> => post(ISSUE_NEW, { kind, text })
export const sendComment = (id: number, text: string): Promise<Sent> => post(issueCommentPath(id), { text })

// startChat is the `chat` command with uploads: patrol stores them and adds their paths to the text.
export async function startChat(args: CommandArgs['chat'], files: File[]) {
  const path = '/patrol/api/chat/new'
  const a = await post(path, commandForm(args), files)
  if (a.id) sent.add(a.id)
  if (!a.ok) toast.error(a.flash)
  holdUnsent(path, a)
  return a.ok
}

// The wide tab reports its route silently; a failed report is retried by the next tick.
export const reportWide = async (id: string, route: string) => (await post('/patrol/api/wide', { id, route })).ok

// The Dock page reports its route silently; the next navigation or token change sends it again.
export const reportPage = async (route: string) => (await post('/patrol/page', commandForm({ route }))).ok

// A page script error goes to the journal silently; a failed report is dropped, as reporting it would only raise more.
export const reportPageError = async (message: string, detail: string): Promise<void> => {
  await post('/patrol/api/page-error', { message, detail })
}

// For pagehide, where fetch may be cut: a beacon survives the unload.
export const beaconWide = (id: string, route: string) =>
  !onTailnet() && navigator.sendBeacon('/patrol/api/wide', new URLSearchParams({ t: token(), id, route }))

async function act(path: string, form: Record<string, string | string[]>, files: File[] = []) {
  const a = await post(path, form, files)
  if (!a.ok) toast.error(a.flash)
  else if (a.flash) toast.success(a.flash)
  holdUnsent(path, a)
  return a.ok
}

// A post toasts only its error; the new item in its list is the feedback.
async function answered(path: string, form: Record<string, string | string[]>, files: File[] = []) {
  const a = await post(path, form, files)
  if (!a.ok) toast.error(a.flash)
  holdUnsent(path, a)
  return a
}

const quiet = async (path: string, form: Record<string, string | string[]>, files: File[] = []) =>
  (await answered(path, form, files)).ok

// Opens a pairing on the transport: the URL with its key goes to this tab alone, never the board.
export async function startPairing(transport: Transport): Promise<{ url: string; expires: number } | null> {
  const a = await post(REMOTE + 'pair', { transport })
  if (!a.ok) toast.error(a.flash)
  return a.ok && a.url ? { url: a.url, expires: a.expires ?? 0 } : null
}
export const approvePairing = (claim: string, code: string) => quiet(REMOTE + 'approve', { claim, code })
export const cancelPairing = () => quiet(REMOTE + 'cancel', {})
// On the desktop it forgets the device id; on the tailnet the phone forgets itself.
export const forgetDevice = (id?: number) => quiet(REMOTE + 'forget', id == null ? {} : { id: String(id) })
// The phone's claim of the pairing key: the code the user types on the desktop, or null when the key is refused.
export async function claimPairing(key: string): Promise<string | null> {
  const a = await post(REMOTE + 'claim', { key })
  return a.ok && a.code ? a.code : null
}
// The claim's state: waiting, gone, or approved once the device cookie is set; '' when patrol did not answer.
export const pollPairing = async () => (await post(REMOTE + 'poll', {})).state ?? ''
// Creates the phone's passkey and registers it on its device.
export async function addPasskey(): Promise<Sent> {
  const a = await post(PASSKEY + 'options', {})
  if (!a.ok) return a
  const { challenge = '', rp = '', handle = '', name = '' } = a
  return withPasskey(
    () => createPasskey({ challenge, rp, handle, name }),
    made => post(PASSKEY + 'register', made),
    cancelled('No passkey was added.'),
  )
}

export const answerAsk = (ask: number, key: string, text: string, files: File[] = []) =>
  act(askPath(ask), { key, text }, files)

// The user's answer to the planner's open question: an option key, free text, or both.
export const answerTaskAsk = (key: string, id: number, option: string, text: string, files: File[] = []) =>
  quiet(taskAskPath(key, id), { key: option, text }, files)

export const addInstruction = (text: string, detail: string, target: string, repos: string[], askOff: boolean) =>
  act('/patrol/api/instruction', { text, detail, target, repos: repos.join(' '), ask_off: String(askOff) })
export const editInstruction = (
  id: number,
  text: string,
  detail: string,
  target: string,
  repos: string[],
  askOff: boolean,
) =>
  act('/patrol/api/instruction/edit', {
    id: String(id),
    text,
    detail,
    target,
    repos: repos.join(' '),
    ask_off: String(askOff),
  })
export const noteInstruction = (id: number, repo: string, note: string) =>
  act('/patrol/api/instruction/note', { id: String(id), repo, note })
export const approveInstruction = (id: number) => act('/patrol/api/instruction/approve', { id: String(id) })
export const rejectInstruction = (id: number, reason: string) =>
  act('/patrol/api/instruction/reject', { id: String(id), reason })
export const deleteInstruction = (id: number) => act('/patrol/api/instruction/delete', { id: String(id) })
export const commentIssue = (id: number, text: string, files: File[] = []) =>
  quiet(issueCommentPath(id), { text }, files)
export const sayArea = (agent: string, text: string, files: File[] = []) =>
  quiet('/patrol/api/area/' + encodeURIComponent(agent) + '/say', { text }, files)
export const areaFileUrl = (message: number, n: number) => `/patrol/api/area/message/${message}/file/${n}`
export const deliveryFileUrl = (message: number, n: number) => `/patrol/api/delivery/${message}/file/${n}`
// The filed issue's id, 0 when the answer names none, false when refused.
export async function newIssue(kind: string, text: string, files: File[] = []): Promise<number | false> {
  const a = await answered(ISSUE_NEW, { kind, text }, files)
  return a.ok && (a.issue ?? 0)
}

const review = (id: string) => '/patrol/api/review/' + encodeURIComponent(id)
export const editFinding = (id: string, n: number, form: { comment?: string; status?: string }) =>
  quiet(review(id) + '/finding/' + n, form)
export const postFindings = (id: string, comments: Record<number, string>, ns: number[]) =>
  act(review(id) + '/post', {
    n: ns.map(String),
    ...Object.fromEntries(ns.map(n => ['comment-' + n, comments[n] ?? ''])),
  })

export const postReplies = (
  id: number,
  rows: { thread: string; body: string; open: boolean; skip: boolean }[],
  answer: string,
) =>
  act('/patrol/api/part/' + id + '/post', {
    thread: rows.map(r => r.thread),
    body: rows.map(r => r.body),
    open: rows.map(r => String(r.open)),
    skip: rows.map(r => String(r.skip)),
    answer,
  })

export const shipPart = (
  id: number,
  reviewers: string[],
  text: string,
  fix: number[],
  accept: number[],
  files: File[] = [],
  mr: { subject?: string; description?: string } = {},
) =>
  act(
    '/patrol/api/part/' + id + '/ship',
    { reviewers, text, fix: fix.map(String), accept: accept.map(String), ...mr },
    files,
  )

// A read patrol refused, with the answer's status.
export class RefusedRead extends Error {
  readonly status: number
  constructor(message: string, status: number) {
    super(message)
    this.status = status
  }
}

async function fetchOk(path: string, signal?: AbortSignal): Promise<Response> {
  if (isDry()) return new Promise<Response>(() => {})
  const r = await fetch(path, { cache: 'no-store', signal })
  if (!r.ok) throw new RefusedRead((await r.text()).trim() || r.statusText, r.status)
  return r
}

async function get<T>(path: string, signal?: AbortSignal): Promise<T> {
  return (await fetchOk(path, signal)).json()
}

const enc = encodeURIComponent
export const getTask = (key: string, signal?: AbortSignal) => get<TaskDetail>('/patrol/api/task/' + enc(key), signal)
export const getConfig = (signal?: AbortSignal) => get<ConfigView>('/patrol/api/config', signal)
export const getReview = (id: string, signal?: AbortSignal) => get<ReviewDetail>(review(id), signal)
// A page of the journal, oldest first: the newest events before `q.before` that `q` selects.
export const getJournal = (q: URLSearchParams, signal?: AbortSignal) =>
  get<Event[] | null>('/patrol/api/journal?' + q.toString(), signal)
type DeliveryQuery = {
  member?: string
  kind?: string
  state?: string
  item?: number
  settled?: boolean
  runs?: boolean
}

// The query string of a filter, empty values left out; also the key a poll of it is kept under.
export function deliveryQuery(f: DeliveryQuery): string {
  const q = new URLSearchParams()
  for (const k of ['member', 'kind', 'state'] as const) if (f[k]) q.set(k, f[k])
  if (f.item && f.item > 0) q.set('item', String(f.item))
  if (f.settled) q.set('settled', 'true')
  if (f.runs) q.set('runs', 'true')
  return q.toString()
}

// The open deliveries, and with `settled` those that ended in the last day, with `runs` also the item steps and area runs.
export const getDeliveries = (f: DeliveryQuery, signal?: AbortSignal) =>
  get<DeliveryRow[]>('/patrol/api/deliveries?' + deliveryQuery(f), signal)
// The open and recently closed subscriptions; with `item` only those of that item.
export const getSubscriptions = (signal?: AbortSignal, item?: number) =>
  get<SubscriptionRow[]>('/patrol/api/subscriptions' + (item ? `?item=${item}` : ''), signal)
// The window of those deliveries, newest first, below the cursor `before`, with the total and the counts of the whole list.
export const getDeliveryWindow = (f: DeliveryQuery, before: string, signal?: AbortSignal) =>
  get<DeliveryPage>(`/patrol/api/deliveries/window?${deliveryQuery(f)}&before=${enc(before)}`, signal)
// The window of the subscriptions, newest first, below the cursor `before`.
export const getSubscriptionWindow = (before: string, signal?: AbortSignal) =>
  get<SubscriptionPage>(`/patrol/api/subscriptions/window?before=${enc(before)}`, signal)
export const getRecord = (table: string, id: string, signal?: AbortSignal) =>
  get<RecordView>('/patrol/api/record/' + enc(table) + '/' + enc(id), signal)
// The page of `src.col` rows that reference the record, below the key `before`; empty `before` is the first page.
export const getRecordIn = (
  table: string,
  id: string,
  src: string,
  col: string,
  before: string,
  signal?: AbortSignal,
) =>
  get<RecordPage>(
    '/patrol/api/record/' + enc(table) + '/' + enc(id) + '/in/' + enc(src) + '/' + enc(col) + '?before=' + enc(before),
    signal,
  )
// A job's finished runs, newest first: the next 20 below run id `before`, 0 for the newest.
export const getJobRuns = (job: string, before: number, signal?: AbortSignal) =>
  get<JobRunPage>('/patrol/api/job-runs?job=' + enc(job) + '&before=' + before, signal)
// The page of a check's attempts, newest first, below id `before`; 0 is the first page.
export const getCheckRuns = (check: string, before: number, signal?: AbortSignal) =>
  get<CheckRunPage>('/patrol/api/check-runs?check=' + enc(check) + '&before=' + before, signal)
// Every schema table with its owner feature, row count and size.
export const getTables = (signal?: AbortSignal) => get<TableInfo[]>('/patrol/api/tables', signal)
// The page of a table's newest rows below the key `before`; empty `before` is the first page.
export const getTableRows = (table: string, before: string, signal?: AbortSignal) =>
  get<TablePage>('/patrol/api/tables/' + enc(table) + '?before=' + enc(before), signal)
// The cards that fetch their own board keys on their full page.
export type CardName = 'chats' | 'progress' | 'research' | 'group' | 'loose' | 'issues' | 'garage' | 'engine'
export const getCard = (name: string, signal?: AbortSignal) =>
  get<Partial<Dashboard>>('/patrol/api/card/' + name, signal)
export const getFeatureSessions = (name: string, signal?: AbortSignal) =>
  get<EndedRow[]>('/patrol/api/feature/' + enc(name) + '/sessions', signal)
export const getFile = async (key: string, name: string, signal?: AbortSignal) =>
  (await fetchOk('/patrol/api/task/' + enc(key) + '/file/' + enc(name), signal)).text()
export const researchUrl = (slug: string, name: string) => '/patrol/api/research/' + enc(slug) + '/file/' + enc(name)
export const getPrompt = async (path: string, signal?: AbortSignal) =>
  (await fetchOk('/patrol/api/prompt?path=' + enc(path), signal)).text()
export const getMemory = (agent: string, signal?: AbortSignal) =>
  get<string[]>('/patrol/api/agent/' + enc(agent) + '/memory', signal)
export const getMemoryFile = async (agent: string, path: string, signal?: AbortSignal) =>
  (await fetchOk('/patrol/api/agent/' + enc(agent) + '/memory/file?path=' + enc(path), signal)).text()
export const getDiff = (key: string, repo: string, branch: string, scope = '') =>
  get<Diff>(
    '/patrol/api/task/' +
      enc(key) +
      '/diff?repo=' +
      enc(repo) +
      '&branch=' +
      enc(branch) +
      (scope ? '&scope=' + scope : ''),
  )
export const getIssueDiff = (id: number) => get<Diff>('/patrol/api/issue/' + id + '/diff')
export const getIssue = (id: number, signal?: AbortSignal) => get<ItemView>('/patrol/api/issue/' + id, signal)
// An open issue as a phone may read it; a RefusedRead of 404 for any other.
export const getPhoneIssue = (id: number, signal?: AbortSignal) =>
  get<PhoneIssue>('/patrol/api/phone/issue/' + id, signal)
// `hash` names the shots' contents, so no cached older shot stands in for one.
export const phoneShotUrl = (id: number, aid: number, hash?: string) =>
  `/patrol/api/phone/issue/${id}/file/${aid}` + (hash ? '?v=' + hash : '')
// The window of an item's banter, newest first, below the cursor `before`; empty `before` is the newest.
export const getIssueBanter = (id: number, before: string, signal?: AbortSignal) =>
  get<BanterPage>(`/patrol/api/issue/${id}/banter?before=${enc(before)}`, signal)
// The window of an agent's banter, newest first, below the cursor `before`; empty `before` is the newest.
export const getAreaBanter = (agent: string, before: string, signal?: AbortSignal) =>
  get<BanterPage>('/patrol/api/area/' + enc(agent) + '/banter?before=' + enc(before), signal)
export const getItemDocs = (id: number, kind: string, signal?: AbortSignal) =>
  get<DocVersion[]>(`/patrol/api/item/${id}/docs/${kind}`, signal)
export const sharedUrl = (key: string, name: string) => '/patrol/api/task/' + enc(key) + '/shared/' + enc(name)
export const commentTask = (key: string, text: string, files: File[] = []) =>
  quiet('/patrol/api/task/' + enc(key) + '/comment', { text }, files)
