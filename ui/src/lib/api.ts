import { toast } from 'sonner'

import { PAGE_COMMAND_ENTRIES } from '../api/manifest'
import { fixtureRead, fixtureState } from '../fixtures/fixture'
import { keyed, pageFetch } from './credential'
import { confirmOpen, keepConfirm, keepPush, onTailnet, onView, passkeyState, tailnetToken } from './entry'
import { errorText } from './error'
import { createPasskey, signAction } from './passkey'
import { token, updating } from './store'

import type { Event } from '../api/journal'
import type { CommandArgs, CommandName, EntryPoint } from '../api/manifest'
import type { Page as JobRunPage } from '../api/jobrun'
import type { DocVersion, ItemView } from '../api/tracker'
import type {
  BanterPage,
  CallPage,
  CheckRunPage,
  ClaimReply,
  ConfigView,
  Dashboard,
  DeliveryPage,
  DeliveryRow,
  EndedRow,
  HealthFigureDetail,
  IssueReply,
  PairReply,
  PasskeyChallengeReply,
  PasskeyOptionsReply,
  Plan,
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
  Partial<PairReply & ClaimReply & PollReply & PasskeyOptionsReply & PasskeyChallengeReply & IssueReply> & {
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

export const MAC_ONLY = 'Do this on the Mac'
const NO_PASSKEY = 'Add a passkey to act from this phone.'
const TAILNET_REFUSED: Answer = { ok: false, flash: MAC_ONLY + '.' }
const PASSKEY_REFUSED: Answer = { ok: false, flash: NO_PASSKEY }
const VIEW_REFUSED: Answer = { ok: false, flash: 'This view is read-only.' }

const REMOTE = '/patrol/api/remote/'
const PASSKEY = REMOTE + 'passkey/'
// What a phone posts without its passkey: its pairing, its passkey and forgetting itself; any other post is an action.
const UNSIGNED_POSTS = new Set([
  REMOTE + 'claim',
  REMOTE + 'poll',
  REMOTE + 'forget',
  PASSKEY + 'options',
  PASSKEY + 'register',
  PASSKEY + 'challenge',
  '/patrol/api/here',
])
// What only the Mac posts: a phone's pairing and the desktop's own reports.
const MAC_POSTS = new Set([REMOTE + 'pair', REMOTE + 'approve', REMOTE + 'cancel', '/patrol/api/page-error'])

const COMMAND_ENTRIES = new Map<string, readonly EntryPoint[]>(Object.entries(PAGE_COMMAND_ENTRIES))

// A built-in command only the Mac serves; patrol judges a local feature's.
const macCommand = (cmd: string) => !(COMMAND_ENTRIES.get(cmd)?.includes('tailnet') ?? true)

const macPost = (path: string) => MAC_POSTS.has(path) || macCommand(path.replace(/^\/patrol\//, ''))

// Why this page may not send the command: on a phone, one only the Mac serves or any without the phone's passkey.
export function phoneWhy(cmd: string) {
  if (!onTailnet()) return undefined
  if (macCommand(cmd)) return MAC_ONLY
  return passkeyState() === 'on' ? undefined : NO_PASSKEY
}

type Form = Record<string, string | string[]>

const cancelled = (what: string): Answer => ({ ok: false, flash: 'Face ID was cancelled. ' + what, cancelled: true })
const UNSIGNED = cancelled('Nothing was sent.')

async function post(path: string, form: Form, files: File[] = []): Promise<Answer> {
  if (onView()) return VIEW_REFUSED
  const tailnet = onTailnet()
  if (tailnet && macPost(path)) return TAILNET_REFUSED
  // A command id whose outcome never comes keeps the preview's New chat waiting.
  if (fixtureState() === 'chat-wait' && path === '/patrol/api/chat/new') return { ok: true, flash: '', id: 'chat-wait' }
  if (isDry() || fixtureState() === 'sent') return { ok: true, flash: '' }
  if (updating() && path !== '/patrol/reload' && path !== '/patrol/reset')
    return { ok: false, flash: 'patrol is updating' }
  if (tailnet && !UNSIGNED_POSTS.has(path)) {
    if (fixtureState() === 'passkey-cancel') return UNSIGNED
    if (passkeyState() !== 'on') return PASSKEY_REFUSED
    if (!fixtureState()) return confirmOpen() ? sendInWindow(path, form, files) : sign(path, form, files)
  }
  return send(path, form, files)
}

// Sends the action unsigned; patrol may have closed the window meanwhile, which its refusal's header tells.
async function sendInWindow(path: string, form: Form, files: File[]): Promise<Answer> {
  const a = await send(path, form, files)
  return a.ok || a.down || confirmOpen() ? a : sign(path, form, files)
}

// The passkey signs the action on patrol's challenge for this path and form, its files going with the signed send.
// Safari shows Face ID only within the tap, so nothing is awaited ahead of the challenge's fetch.
async function sign(path: string, form: Form, files: File[]): Promise<Answer> {
  const a = await send(PASSKEY + 'challenge', { ...form, passkey_path: path })
  if (!a.ok) return a
  const { challenge = '', rp = '', credential = '' } = a
  return withPasskey(
    () => signAction({ challenge, rp, credential }),
    proof => send(path, { ...form, ...proof }, files),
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
    const r = await pageFetch(path, {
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

// How patrol took a post: `id` names a command's outcome; `cancelled` says the user dismissed Face ID, so nothing went
// out.
export type Sent = Pick<Answer, 'ok' | 'flash' | 'id' | 'down' | 'cancelled' | 'issue'>

const ISSUE_NEW = '/patrol/api/issue/new'
const issueCommentPath = (id: number) => '/patrol/api/issue/' + id + '/comment'

// startChat is the `chat` command: patrol stores the uploads and adds their paths to the text.
export async function startChat(args: CommandArgs['chat'], files: File[]): Promise<Sent> {
  const path = '/patrol/api/chat/new'
  const a = await post(path, commandForm(args), files)
  if (a.id) sent.add(a.id)
  if (!a.ok) toast.error(a.flash)
  holdUnsent(path, a)
  return a
}

// The Dock or Bridge page reports its route silently; the next navigation or token change sends it again.
export const reportPage = async (route: string) => (await post('/patrol/page', commandForm({ route }))).ok

// A page script error goes to the journal silently; a failed report is dropped, as reporting it would only raise more.
export const reportPageError = async (message: string, detail: string): Promise<void> => {
  await post('/patrol/api/page-error', { message, detail })
}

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

// Keeps the phone's push subscription on its device.
export async function subscribePush(sub: PushSubscription): Promise<Sent> {
  const { endpoint = '', keys = {} } = sub.toJSON()
  const a = await post(REMOTE + 'push/subscribe', { endpoint, p256dh: keys.p256dh ?? '', auth: keys.auth ?? '' })
  if (a.ok) keepPush()
  return a
}

// Tells patrol, silently, that the user is on the page.
export const reportHere = async (): Promise<void> => {
  await post('/patrol/api/here', {})
}

// On the desktop it sends a test notification to the device id; a phone sends one to itself.
export const testPush = (id?: number) => act(REMOTE + 'push/test', id == null ? {} : { id: String(id) })

export const answerAsk = (
  ask: number,
  key: string,
  text: string,
  files: File[] = [],
  fix: number[] = [],
  accept: number[] = [],
) =>
  act(
    askPath(ask),
    { key, text, ...(fix.length && { fix: fix.map(String) }), ...(accept.length && { accept: accept.map(String) }) },
    files,
  )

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
  draft = false,
) =>
  act(
    '/patrol/api/part/' + id + '/ship',
    { reviewers, text, fix: fix.map(String), accept: accept.map(String), ...mr, ...(draft && { draft: 'true' }) },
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
  const failed = fixtureRead(path, signal)
  if (failed) return failed
  const r = await pageFetch(path, { cache: 'no-store', signal })
  if (!r.ok) throw new RefusedRead((await r.text()).trim() || r.statusText, r.status)
  return r
}

export const isPatrolFile = (url: string) => url.startsWith('/patrol/api/')

// The href that opens a patrol file in its own tab: a link's request has no credential, so there a page draws it.
export const fileHref = (url: string) =>
  keyed() && isPatrolFile(url) ? '/patrol?file=' + encodeURIComponent(url) : url

// Any other type is text: a blob: page has this page's origin, so it is never HTML or SVG.
const PICTURES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp']

export async function fileBlob(url: string, signal?: AbortSignal): Promise<Blob> {
  const r = await pageFetch(url, { signal })
  if (!r.ok) throw new RefusedRead((await r.text()).trim() || r.statusText, r.status)
  const type = r.headers.get('Content-Type')?.split(';')[0].trim() ?? ''
  return new Blob([await r.arrayBuffer()], { type: PICTURES.includes(type) ? type : 'text/plain' })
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
// The window of the tool calls the filter `query` narrows to, newest first, below the cursor `before`.
export const getCalls = (query: string, before: string, signal?: AbortSignal) =>
  get<CallPage>(
    `/patrol/api/calls?${query}&before=${enc(before)}${fixtureState() === 'calls-bare' ? '&bare=1' : ''}`,
    signal,
  )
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
// The plans of every agent, the open ones first, the longest without progress on top.
export const getPlans = (signal?: AbortSignal) => get<Plan[]>('/patrol/api/plans', signal)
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
export const getReviewDiff = (id: number, signal?: AbortSignal) =>
  get<Diff>('/patrol/api/review/' + id + '/diff', signal)
export const getIssue = (id: number, signal?: AbortSignal) => get<ItemView>('/patrol/api/issue/' + id, signal)
const LAND_STATES = ['land-pairs', 'land-mockup-result', 'land-no-pairs']
// The window of an item's banter, newest first, below the cursor `before`; empty `before` is the newest.
export const getIssueBanter = async (id: number, before: string, signal?: AbortSignal) => {
  const page = await get<BanterPage>(`/patrol/api/issue/${id}/banter?before=${enc(before)}`, signal)
  const state = fixtureState()
  if (id !== 109 || before || !state || !LAND_STATES.includes(state)) return page
  return (await import('../fixtures/land-shots')).withLandShots(state, page)
}
// The window of an agent's banter, newest first, below the cursor `before`; empty `before` is the newest.
export const getAreaBanter = (agent: string, before: string, signal?: AbortSignal) =>
  get<BanterPage>('/patrol/api/area/' + enc(agent) + '/banter?before=' + enc(before), signal)
// A figure of a leader's Health by week, with the items behind it.
export const getHealthFigure = (agent: string, name: string, signal?: AbortSignal) =>
  get<HealthFigureDetail>('/patrol/api/area/' + enc(agent) + '/figure/' + enc(name), signal)
export const getItemDocs = (id: number, kind: string, signal?: AbortSignal) =>
  get<DocVersion[]>(`/patrol/api/item/${id}/docs/${kind}`, signal)
export const sharedUrl = (key: string, name: string) => '/patrol/api/task/' + enc(key) + '/shared/' + enc(name)
export const commentTask = (key: string, text: string, files: File[] = []) =>
  quiet('/patrol/api/task/' + enc(key) + '/comment', { text }, files)
