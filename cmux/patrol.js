// patrol sidebar: switch only — patrol over its own workspaces, the features' blocks led by a leader row, the chats, the entries and
// the other features' blocks, then every other workspace; the Dock has the rest. Commands go to patrol as typed lines.

// One meaning per color, as on the page: a row's dot and its status word share it.
const C = { work: "#3B82F6", you: "#F59E0B", fail: "#E5484D", claude: "#8B5CF6", team: "#14B8A6", done: "#22C55E", idle: "#7f7f7f" };

const ROOT = ""; // patrol sidebar install and patrol run write this checkout's path here
const ROOT_PARENT = ROOT.slice(0, ROOT.lastIndexOf("/"));

// The sidebar's own failures go to patrol as `error KIND MESSAGE` lines, each once per load. A report made while the board
// is parsed only queues: sending reads the board, so flushReports sends it from a tap or the root view.
const REPORT_MAX = 300;
const reported = new Set();
let reportQueue = [];
function report(kind, message) {
  const text = String(message).replace(/[\r\n]+/g, " ").trim().slice(0, REPORT_MAX);
  const line = "error " + kind + " " + text;
  if (!text || reported.has(line)) return;
  reported.add(line);
  reportQueue.push(line);
  if (kind !== "board") flushReports();
}
function flushReports() {
  const lines = reportQueue;
  reportQueue = [];
  for (const line of lines) send(line);
}
const failure = (e) => e?.message ?? e;

// A failed cmux call, thrown or rejected, is reported as `cmux METHOD: error`.
function cmuxCall(method, params) {
  const fail = (e) => report("cmux", method + ": " + failure(e));
  try {
    const result = cmux(method, params);
    if (result && typeof result.catch === "function") result.catch(fail);
    return result;
  } catch (e) {
    fail(e);
  }
}

// A row that fails to build draws nothing.
function renderRow(build, e) {
  try {
    return build(e);
  } catch (err) {
    report("render", "row " + e()?.type + ": " + failure(err));
    return Spacer({ minLength: 0 });
  }
}

const patrol = computed(() =>
  (data.workspaces() ?? []).find((w) => (w.description ?? "").startsWith('{"name":"patrol"')));

// A string signal: the board is parsed again only when patrol published something new.
const description = computed(() => patrol()?.description ?? "");
const board = computed(() => {
  const d = description();
  if (!d) return null;
  try { return JSON.parse(d); } catch (e) { report("board", "bad board: " + failure(e)); return null; }
});

// patrol renews `beat` every `beat_every` seconds; three missed beats and a margin (beatStale) is a dead patrol whose terminal would swallow commands, two (beatStaleSoon) a late one.
const BEAT_EVERY = 30;
const BEAT_MARGIN = 5;
const beatEvery = () => board()?.beat_every || BEAT_EVERY;
const beatStale = () => 3 * beatEvery() + BEAT_MARGIN;
const beatStaleSoon = () => 2 * beatEvery() + BEAT_MARGIN;
const now = () => data.clock()?.epoch ?? Date.now() / 1000;
const beatAge = () => now() - (board()?.beat ?? now());
// Liveness is judged on a LIVENESS_TICK-second tick, so it recomputes per tick or board change, not every second, and the row list does not redraw.
const LIVENESS_TICK = 15;
const tick = computed(() => Math.floor(now() / LIVENESS_TICK));
const tickAge = () => tick() * LIVENESS_TICK - (board()?.beat ?? tick() * LIVENESS_TICK);
const aliveNow = computed(() => {
  const b = board();
  return !!b && (!b.beat || tickAge() < beatStale());
});
const staleNow = computed(() => aliveNow() && !!board()?.beat && tickAge() >= beatStaleSoon());
const alive = () => aliveNow();
const stale = () => staleNow();

// A stop is pending on its target until patrol publishes its action, at most PENDING_WAIT seconds.
const PENDING_WAIT = 15;
const [pending, setPending] = signal({});
const isPending = (key) => {
  const at = pending()[key];
  return !!at && !((board()?.actions?.[key]?.at ?? 0) >= at) && alive() && now() - at < PENDING_WAIT;
};
// A reload stays queued or running until the build fails or the new patrol publishes a board.
const reloading = () => alive() && ["queued", "running"].includes(board()?.actions?.reload?.state);

// Commands the sidebar could not send, shown under the patrol row for NOTICE_SHOWN seconds.
const NOTICE_SHOWN = 60;
const [notices, setNotices] = signal([]);
const notice = (text) => setNotices([...notices().filter((n) => now() - n.at < NOTICE_SHOWN), { text, at: now() }]);
const noticeText = () => notices().filter((n) => now() - n.at < NOTICE_SHOWN).map((n) => n.text).join(" · ");

// Lines go to patrol's own terminal by the surface it publishes, whatever the order of its workspace's tabs.
const SEND_TEXT = "surface.send_text";
function send(line) {
  flushReports();
  const p = patrol();
  const surface = board()?.surface;
  const tab = (p?.tabs ?? []).find((t) => t.surfaceId && (!surface || t.surfaceId === surface));
  if (!tab) return notice("patrol is not running · " + line);
  if (board() && !alive()) return notice("patrol is not responding, restart it · " + line);
  const [cmd, target] = line.split(" ");
  if (!["browse", "panel", "bridge", "lookout", "show", "main-page", "error", "open"].includes(cmd)) setPending({ ...pending(), [target || cmd]: now() });
  const unsent = () => notice("could not send · " + line);
  try {
    const result = cmux(SEND_TEXT, { workspace_id: p.id, surface_id: tab.surfaceId, text: line + "\r" });
    if (result && typeof result.catch === "function") result.catch(unsent);
  } catch (e) {
    unsent();
  }
}

// copy writes the clipboard from the click itself, the only moment the host honours it; else patrol does.
const copy = (text) => (typeof clipboard !== "undefined" && clipboard.write(text)) || send("copy " + text);

// Mounts view() only while cond() holds, instead of hiding it at zero width.
const when = (cond, view) => ForEach({ items: () => (cond() ? [{ id: "1" }] : []), key: (i) => i.id }, () => view());

// Rows keep only the workspace fields they read, so a tick of agent activity does not rebuild them.
const slim = (w) => w && {
  id: w.id, title: w.title, selected: w.selected, description: w.description, unread: w.unread, latestPrompt: w.latestPrompt,
  directory: w.directory, group: w.group,
  tabs: (w.tabs ?? []).map((t) => ({ surfaceId: t.surfaceId, title: t.title, type: t.type, focused: t.focused })),
  agents: (w.agents ?? []).map((a) => ({ status: a.status, surfaceId: a.surfaceId, sinceEpoch: a.sinceEpoch, title: a.title })),
};

// cmux draws no images in menu items, so the symbol becomes a glyph in front of the label.
const GLYPH = { pin: "📌", pencil: "✎", "stop.fill": "■", "arrow.clockwise": "↻", power: "⏻",
  terminal: ">_", "doc.on.doc": "❐", "doc.text": "≡", "xmark.rectangle": "✖", "pause.fill": "‖", "play.fill": "▶",
  "xmark.octagon": "⊗", book: "❡", "sidebar.right": "◨", macwindow: "▣", "wifi.slash": "⊘", wifi: "◉", globe: "🌐",
  "arrow.triangle.2.circlepath": "⇄" };
// An item { id, divider: true } draws a separator.
function menu(items) {
  return [ForEach({ items: () => items().filter(Boolean), key: (a) => a.id },
    (a) => (a().divider ? Divider()
      : Button(() => (GLYPH[a().icon] ? GLYPH[a().icon] + "  " : "") + a().label, () => runItem(a)).destructive(!!a().danger)))];
}
function runItem(a) {
  try {
    return a().run();
  } catch (e) {
    report("render", "menu " + a()?.id + ": " + failure(e));
  }
}

// A status is { color, icon, count, off }: off draws the dot hollow, for something not running.
function dot(status, size = 9) {
  return Circle({ size }).fill(() => (status().off ? "clear" : status().color))
    .stroke(() => (status().off ? status().color : "clear")).strokeWidth(1.5);
}
const mark = (status) => when(() => !!status().icon, () => HStack({ spacing: 2 }, [
  Image(() => status().icon).font(11).color(() => status().color),
  when(() => status().count > 0, () => Text(() => String(status().count)).font(10).monospaced().weight("semibold").color(() => status().color)),
]).fixedSize());

const [startedAt, setStartedAt] = signal(0);
// A first run may build Go and npm before the board appears.
const STARTING = 180;
const starting = () => !board() && now() - startedAt() < STARTING;

// The title of the workspace a quit patrol leaves to its chats, ChatsTitle in app/internal/cmux/cmux.go.
const CHATS_TITLE = "chats";

// Closes patrol's workspace; while a session runs beside patrol there, only patrol's own tab.
function closePatrol() {
  const { id, agents } = patrol();
  const own = board()?.surface;
  if (!own || !(agents ?? []).some((a) => a.status !== "ended" && a.surfaceId && a.surfaceId !== own)) {
    return cmuxCall("workspace.close", { workspace_id: id, force: true });
  }
  cmuxCall("workspace.action", { action: "rename", workspace_id: id, title: CHATS_TITLE });
  cmuxCall("workspace.action", { action: "set-description", workspace_id: id, description: "" });
  cmuxCall("surface.close", { surface_id: own });
}

// A dead patrol's workspace closes and a new one starts in its place; a tap while starting does nothing.
function startPatrol() {
  if (starting()) return;
  if (patrol()) closePatrol();
  setStartedAt(now());
  cmuxCall("workspace.create", { title: "patrol", cwd: ROOT, initial_input: "zsh scripts/start\r", focus: false });
}

// Without a board, or with a stale one, patrol cannot read commands: only closing its terminal stops it.
function stopPatrol() {
  if (board() && alive()) return send("stop");
  closePatrol();
}

// The card opens as an .md tab, so the terminal is the agent's tab or the first other one.
const terminalOf = (w) =>
  w.agents?.[0]?.surfaceId ?? (w.tabs ?? []).find((t) => t.surfaceId && !(t.title ?? "").endsWith(".md"))?.surfaceId;

// The workspace as the session on surface has it. Sessions may share patrol's workspace and the one a quit patrol left,
// so there it is that session's tab and agent alone.
function ownView(w, surface) {
  if (!w || !surface || (w.id !== patrol()?.id && w.title !== CHATS_TITLE)) return w;
  const own = (x) => x.surfaceId === surface;
  return { ...w, description: undefined, unread: 0, latestPrompt: undefined, tabs: w.tabs.filter(own), agents: w.agents.filter(own) };
}

function openTerminal(w, surface = terminalOf(w)) {
  cmuxCall("workspace.select", { workspace_id: w.id });
  if (surface) cmuxCall("surface.focus", { workspace_id: w.id, surface_id: surface });
}

function focusSurface(surface) {
  const w = patrol();
  if (!w) return;
  cmuxCall("workspace.select", { workspace_id: w.id });
  if (surface) cmuxCall("surface.focus", { workspace_id: w.id, surface_id: surface });
}

function openFile(title, path) {
  const w = patrol();
  if (!w) return;
  const tab = (w.tabs ?? []).find((t) => t.title === title);
  if (tab) return focusSurface(tab.surfaceId);
  cmuxCall("workspace.select", { workspace_id: w.id });
  cmuxCall("file.open", { path, workspace_id: w.id, focus: true });
}

const showPatrol = () => (board()?.surface ? focusSurface(board().surface) : patrol() && openTerminal(patrol()));

const pageOpen = () => alive() && !!board()?.dashboard;
// Bridge is on while patrol's workspace holds the Bridge tab and the Dock is closed.
const bridge = () => alive() && !!board()?.bridge_tab && !!board()?.no_dock_page;
const pick = (route) => alive() && send("show " + route);
const openDock = (route) => { pick(route); send("panel dock"); };
// The Bridge tab is on screen while patrol's workspace is selected and it is the focused tab there.
const bridgeShown = () => {
  const p = patrol();
  const id = board()?.bridge_surface;
  return !!p?.selected && !!id && (p.tabs ?? []).some((t) => t.focused && t.surfaceId === id);
};
// The open route as a command argument: `bridge` refuses a raw #.
const routeArg = () => (litPage() || "patrol").split("/").map(encodeURIComponent).join("/");
// Where a click of the patrol row's button and of the menu's switch leads; with neither page shown the button opens the
// Dock (run) and the menu still goes to Bridge (menuRun).
const viewSwitch = () => {
  const toBridge = () => send("bridge " + routeArg());
  if (bridge()) {
    return bridgeShown() ? { icon: "sidebar.right", label: "Switch to Lookout", run: () => send("lookout " + routeArg()) }
      : { icon: "macwindow", label: "Show Bridge", run: () => send("bridge") };
  }
  if (!board()?.no_dock_page) return { icon: "macwindow", label: "Switch to Bridge", run: toBridge };
  return { icon: "sidebar.right", menuIcon: "macwindow", label: "Switch to Bridge", tinted: true, run: () => openDock("patrol"), menuRun: toBridge };
};
// A page row switches no terminal: its page opens in the Dock, or in Bridge in the Bridge tab.
const go = (route) => {
  if (!alive()) return;
  if (bridge()) return send("bridge " + route);
  pick(route);
  if (board()?.no_dock_page) send("panel dock");
};

// Stop and update take a second tap within ARMED seconds; the first paints the button.
const ARMED = 5;
const [armed, setArmed] = signal({ key: "", at: 0 });
const isArmed = (key) => armed().key === key && now() - armed().at < ARMED;
const twoTaps = (key, run) => () => (isArmed(key) ? (setArmed({ key: "", at: 0 }), run()) : setArmed({ key, at: now() }));
function armedButton(key, icon, color, run) {
  return Image(icon).font(11).color(() => (isArmed(key) ? color : key === "update" ? C.you : "secondary")).padding(5).cornerRadius(7)
    .background(() => (isArmed(key) ? color + "26" : null)).hoverBackground("#7f7f7f33").cursor("pointer")
    .onTap(twoTaps(key, run));
}

// A row whose data did not change keeps its object, so its bindings do not re-run.
function keeper() {
  let lastRows = new Map();
  return (rows) => {
    const next = new Map();
    const out = rows.map((r) => {
      const json = JSON.stringify(r);
      const prev = lastRows.get(r.key);
      const row = prev && prev.json === json ? prev.row : r;
      next.set(r.key, { json, row });
      return row;
    });
    lastRows = next;
    return out;
  };
}
const keepMain = keeper();
const keepPatrol = keeper();
const keepWorkspaces = keeper();
const keepChats = keeper();
const keepFeatures = keeper();
const keepPinned = keeper();

const waiting = (w) => !!w && ((w.unread ?? 0) > 0 || (w.agents ?? []).some((a) => a.status === "needs_input"));
const busy = (w) => (w?.agents ?? []).some((a) => a.status === "working");
const termRank = (w) => (waiting(w) ? 0 : busy(w) ? 1 : 2);

const ago = (epoch) => {
  const m = Math.floor((now() - epoch) / 60);
  return m < 60 ? m + "m" : m < 1440 ? Math.floor(m / 60) + "h" : Math.floor(m / 1440) + "d";
};
const waitedFor = (w) => {
  const a = (w?.agents ?? []).find((x) => x.status === "needs_input");
  if (!a?.sinceEpoch) return "";
  const m = Math.floor((now() - a.sinceEpoch) / 60);
  return m < 1 ? "" : m < 60 ? m + "m" : Math.floor(m / 60) + "h";
};

// A stop marks each session it holds; once one waited stop_after seconds the sidebar offers to force it.
const overdue = (list) => list.some((s) => now() - s.wind_at / 1000 > (board()?.stop_after ?? 300));
const winding = () => (board()?.sessions ?? []).filter((s) => s.wind);

const plural = (n, word) => n + " " + word + (n === 1 ? "" : "s");

// The Garage kinds the patrol row marks and the order the dot takes its color from (the page's copy: ui/src/lib/garage.ts).
const GARAGE_MARKS = [["broken", "exclamationmark.triangle", C.fail], ["running", "gearshape", C.work], ["new", "tray", C.idle], ["issue", "ladybug", "#818cf8"], ["fix", "wrench", C.you]];
const GARAGE_SENIOR = ["broken", "issue", "fix", "running", "new"];
const garageN = (kind) => (board()?.garage ?? []).find((g) => g.kind === kind)?.n ?? 0;
const garageColor = (kind) => GARAGE_MARKS.find((m) => m[0] === kind)[2];

// patrol's icon names only what wants a look and no button of the row shows; checking shows in the dot alone.
const patrolStatus = computed(() => {
  const b = board();
  if (!b) return starting() ? { color: C.work, icon: "play.circle" } : { color: C.idle, icon: "", off: true };
  if (!alive()) return { color: C.fail, icon: "bolt.slash" };
  if (b.stop) return { color: C.work, icon: "stop.circle" };
  if (stale()) return { color: C.you, icon: "clock" };
  if (b.reload?.critical) return { color: C.you, icon: "arrow.clockwise" };
  if (b.stale) return { color: C.you, icon: "" };
  const senior = GARAGE_SENIOR.find((kind) => garageN(kind) > 0);
  if (senior) return { color: garageColor(senior), icon: "" };
  if (b.files) return { color: C.you, icon: "doc.badge.ellipsis", count: b.files };
  if (b.state === "held") return { color: C.idle, icon: "wifi.slash" };
  return { color: b.state === "checking" ? C.work : C.done, icon: "" };
});
const updateLabel = () => (board()?.stale ? "Update patrol" + (board().ahead ? " (" + plural(board().ahead, "commit") + ")" : "")
  + (board().reload?.critical ? " · new work waits" : "") : "Restart patrol");

// The rows of each feature, in the order patrol publishes them.
const featureGroups = (rows) => [...new Set(rows.map((r) => r.feature))].map((feature) => ({ feature, rows: rows.filter((r) => r.feature === feature) }));
const WORKSPACES_ROW = { key: "s:workspaces", type: "section", id: "workspaces", label: "Workspaces" };
const CHATS_ROW = { key: "s:chats", type: "section", id: "chats", label: "Chats" };

// lit-row:start
const featureTone = (tone, colors) => colors[tone] ?? colors.idle;

const TAP_HOLD = 5;

const rowExists = (rows, key) => key === "patrol" || rows.some((r) => r.key === key);

// The row of the terminal on screen: a tap until the selection moves, else the selected workspace's row.
function terminalRow(rows, selected, local = {}) {
  const { tap, now: at = 0 } = local;
  if (tap && tap.sel === (selected?.id ?? "") && at - tap.at < TAP_HOLD && rowExists(rows, tap.key)) return tap.key;
  if (!selected) return "";
  return rows.find((r) => r.ws?.id === selected.id)?.key ?? "";
}

// The published row the page lights: the one with the longest route that is the page or stands over it, never a part.
function publishedKey(page, rows) {
  let key = "";
  let longest = 0;
  for (const r of rows.filter((x) => x.shape !== "part")) {
    // An entry's NAME:SUB is NAME/SUB or NAME%2FSUB in the page's report.
    const own = r.entry && r.route ? [r.route.replace(":", "/"), r.route.replace(":", "%2F")] : r.route ? [r.route] : [];
    for (const route of r.lit ?? own) {
      if (route.length > longest && (page === route || page.startsWith(route + "/"))) [key, longest] = [r.key, route.length];
    }
  }
  return key;
}

// The row of the open page: a tap until the page moves, else the page's route.
function pageRow(page, noPage, rows, local = {}) {
  const { tap, now: at = 0 } = local;
  if (tap && tap.page === page && at - tap.at < TAP_HOLD && rowExists(rows, tap.key)) return tap.key;
  if (noPage || !page) return "";
  return publishedKey(page, rows) || (page === "patrol" || page.startsWith("patrol/") ? "patrol" : "");
}

// A chat's row name: its session title, else cmux's agent title or prompt, never a wrapped message (`<…`).
function chatTitle(s, w) {
  const dflt = "new chat";
  if (s.name.startsWith("chat-agent-")) return s.title || s.name.slice("chat-agent-".length);
  if (s.title && s.title !== dflt) return s.title;
  const plain = (t) => (t && !t.trimStart().startsWith("<") ? t : "");
  return plain(w.agents?.[0]?.title) || plain(w.latestPrompt) || dflt;
}

// moveOrder is the workspace order after dropping id at index of the listed rows; null when nothing moves.
function moveOrder(all, listed, id, index) {
  const rest = listed.filter((r) => r.type === "workspace" && r.id !== id);
  const next = listed.slice(index).find((r) => r.type === "workspace" && r.id !== id) ?? null;
  const order = all.filter((x) => x !== id);
  const at = next ? order.indexOf(next.id) : order.indexOf(rest[rest.length - 1]?.id) + 1;
  if (at < 0) return null;
  order.splice(at, 0, id);
  return order.join() === all.join() ? null : order;
}

// groupRows heads each group at its first member, gathers its members under it and keeps only the header of a collapsed one.
function groupRows(rows, groups, collapsed) {
  const known = new Map(groups.map((g) => [g.id, g]));
  let prev = "";
  const tagged = rows.map((r) => {
    const id = r.type === "tab" ? prev : r.group ?? r.ws?.group;
    prev = known.has(id) ? id : "";
    return [r, prev];
  });
  const out = [];
  const placed = new Set();
  for (const [r, id] of tagged) {
    if (!id) { out.push(r); continue; }
    if (placed.has(id)) continue;
    placed.add(id);
    const shut = id in collapsed ? !!collapsed[id] : !!known.get(id).collapsed;
    out.push({ key: "g:" + id, type: "group", id, name: known.get(id).name, collapsed: shut });
    if (!shut) for (const [m, mid] of tagged) if (mid === id) out.push({ ...m, group: id });
  }
  return out;
}
// lit-row:end

// A workspace's terminal tabs: its card and any browser tab are not.
const isTerm = (t) => !!t.surfaceId && t.type !== "browser" && !(t.title ?? "").endsWith(".md");
// A terminal or browser tab, the card excluded.
const isTab = (t) => isTerm(t) || (!!t.surfaceId && t.type === "browser");

// With 2+ tabs the open workspace lists every one; a closed workspace lists only the terminal tabs whose agent asks you.
function tabRows(w) {
  const tabs = (w.tabs ?? []).filter(isTab);
  if (tabs.length < 2) return [];
  return tabs.flatMap((t) => {
    const a = t.type === "browser" ? undefined : (w.agents ?? []).find((x) => x.surfaceId === t.surfaceId && x.status !== "ended");
    if (!w.selected && a?.status !== "needs_input") return [];
    return [{ key: "k:" + w.id + ":" + t.surfaceId, type: "tab", ws: w.id, surface: t.surfaceId, title: a?.title || t.title || (t.type === "browser" ? "browser" : "terminal"),
      active: !!w.selected && !!t.focused, agent: a && { status: a.status, sinceEpoch: a.sinceEpoch } }];
  });
}

// The page on screen, which the Dock or the Bridge tab reports.
const litPage = () => (!alive() ? "" : board()?.page ?? "");
const noPage = () => !board()?.dashboard || (!!board()?.no_dock_page && !bridge());

// Optimistic workspace edits: each override clears itself once cmux's data agrees.
const [editTick, setEditTick] = signal(0);
const bump = () => setEditTick(editTick() + 1);
let orderOverride = null;
const closedOverride = new Set();
const [editingId, setEditingId] = signal(null);
const [groupingId, setGroupingId] = signal(null);
const collapseOverride = {};

function liveWorkspaces() {
  editTick();
  let ws = data.workspaces() ?? [];
  for (const id of Array.from(closedOverride)) if (!ws.some((w) => w.id === id)) closedOverride.delete(id);
  ws = ws.filter((w) => !closedOverride.has(w.id));
  if (orderOverride) {
    if (ws.map((w) => w.id).join() === orderOverride.join()) orderOverride = null;
    else ws = [...ws].sort((a, b) => orderOverride.indexOf(a.id) - orderOverride.indexOf(b.id));
  }
  return ws;
}

// The rows under patrol's: its terminal, then every browser workspace, whether patrol lives or not.
// ws has no description: patrol's changes on every beat and would rebuild the row.
const patrolEntries = computed(() => {
  const ws = liveWorkspaces();
  const own = patrol()?.id;
  const rowsOf = (type, label, pred) => ws.filter(pred)
    .map((w) => ({ key: "h:" + w.id, type, label, ws: { ...slim(w), description: undefined } }));
  const titled = (title) => (w) => w.id !== own && w.title === title;
  return keepPatrol([
    ...rowsOf("terminal", "app", (w) => w.id === own),
    ...rowsOf("browser", "browser", titled("patrol browser")),
  ]);
});

// The chats without a task: terminals that outlive patrol, so they sit apart from patrol's rows.
const chatEntries = computed(() => {
  if (!alive()) return [];
  const ws = data.workspaces() ?? [];
  const rows = [];
  for (const s of (board()?.sessions ?? []).filter((x) => x.kind === "chat" && !x.task)) {
    const w = ws.find((x) => x.id === s.workspace);
    if (w) rows.push({ key: "x:" + s.name, type: "chat", name: s.name, title: s.title ?? "", ws: ownView(slim(w), s.surface) });
  }
  return keepChats(rows);
});

// The rows patrol publishes that pick keeps, bound to this window: ws is the workspace a row stands for, bellWs the one whose
// bell it shows, wind the sessions its stop waits for. A row whose own workspace is gone is not listed.
const published = (pick) => (board()?.features ?? []).filter(pick).flatMap((r) => {
  const row = { ...r, type: "published" };
  const bound = r.workspace;
  if (!bound) return [row];
  const w = bound.id && ownView(slim((data.workspaces() ?? []).find((x) => x.id === bound.id)), bound.surface);
  if (bound.mode === "row") {
    if (!w) return [];
    row.ws = w;
  }
  if (bound.mode === "bell") row.bellWs = w || null;
  row.wind = (board()?.sessions ?? []).filter((s) => s.wind && bound.stop && s.task === bound.stop)
    .map((s) => ({ name: s.name, wind: s.wind, wind_at: s.wind_at }));
  return [row];
});

// A block whose first row is a leader needs no header and stands above Chats; every other one has its feature's name over it.
const blocks = computed(() => (alive() ? featureGroups(published((r) => !r.entry)) : []));
const isLed = (block) => block.rows[0].shape === "leader";
const entries = computed(() => keepMain(blocks().filter(isLed).flatMap((b) => b.rows)));
const featureEntries = computed(() => keepFeatures(blocks().filter((b) => !isLed(b)).flatMap((b) => b.rows)));
const featureBlocks = computed(() => featureGroups(featureEntries()));
// The Features block: the rows the user added from a feature's page.
const pinnedEntries = computed(() => (alive() ? keepPinned(published((r) => r.entry)) : []));

// The workspaces no other row stands for.
const workspaceEntries = computed(() => {
  const ws = liveWorkspaces();
  const groups = data.groups() ?? [];
  for (const g of groups) if (collapseOverride[g.id] === !!g.collapsed) delete collapseOverride[g.id];
  const claimed = new Set([...patrolEntries(), ...chatEntries(), ...entries(), ...pinnedEntries(), ...featureEntries()].map((e) => e.ws?.id));
  const rows = ws.filter((w) => !claimed.has(w.id)).flatMap((w) => (editingId() === w.id
    ? [{ key: "e:" + w.id, type: "edit", id: w.id, group: w.group, title: w.title ?? "" }]
    : groupingId() === w.id ? [{ key: "n:" + w.id, type: "newgroup", id: w.id, group: w.group }]
    : [{ key: "o:" + w.id, type: "workspace", id: w.id, ws: slim(w), tabs: tabRows(w) }]));
  return keepWorkspaces(groupRows(rows, groups, collapseOverride));
});

const selectedWs = computed(() => (data.workspaces() ?? []).find((w) => w.selected));
const [termTap, setTermTap] = signal(null);
const [pageTap, setPageTap] = signal(null);
const tapTerm = (key) => setTermTap({ key, sel: selectedWs()?.id ?? "", at: now() });
const tapPage = (key) => { if (alive()) setPageTap({ key, page: litPage(), at: now() }); };
const litRows = () => [...patrolEntries(), ...entries(), ...chatEntries(), ...pinnedEntries(), ...featureEntries(), ...workspaceEntries()];
const terminalKey = computed(() => terminalRow(litRows(), selectedWs(), { tap: termTap(), now: termTap() ? now() : 0 }));
const pageKey = computed(() => pageRow(litPage(), noPage(), litRows(), { tap: pageTap(), now: pageTap() ? now() : 0 }));
const settledPageKey = computed(() => pageRow(litPage(), noPage(), litRows(), { tap: null, now: 0 }));
const litBackground = (key) => () => (terminalKey() === key ? "#7f7f7f3d" : null);

// A tapped page row whose page has not opened yet.
const loading = (key) => pageKey() === key && settledPageKey() !== key;
const PAGE_EDGE = "#6366F1";
const PAGE_EDGE_SOON = "#6366F166";
const PAGE_EDGE_WIDTH = 1.5;
// The terminal on screen has a fill, the open page a border; one row may hold both.
const pageLit = (view, key, on = () => pageKey() === key) => view
  .borderColor(() => (!on() ? null : loading(key) ? PAGE_EDGE_SOON : PAGE_EDGE))
  .borderWidth(() => (on() ? PAGE_EDGE_WIDTH : 0))
  .hoverBackground("#7f7f7f1f");

function closeWorkspace(id) {
  closedOverride.add(id);
  bump();
  cmuxCall("workspace.close", { workspace_id: id, force: true });
}

function moveWorkspace(id, index) {
  const all = liveWorkspaces().map((w) => w.id);
  const order = moveOrder(all, workspaceEntries(), id, index);
  if (!order) return;
  orderOverride = order;
  bump();
  cmuxCall("workspace.reorder_many", { workspace_ids: JSON.stringify(order) });
}

function iconButton(name, action, color = "secondary") {
  return Image(name).font(11).color(color).padding(5).cornerRadius(7)
    .hoverBackground("#7f7f7f33").cursor("pointer").onTap(action);
}

// The lit row's text is semibold and primary; the rest is regular and secondary.
// A `when` is a flexible view in an HStack and would split the row's width with the text, so this is one Text.
const litText = (text, size, active, priority = 1, minWidth = undefined) => [
  Text(text).font(size).weight(() => (active() ? "semibold" : "regular")).color(() => (active() ? "primary" : "secondary"))
    .lineLimit(1).truncation("tail").layoutPriority(priority).frame({ minWidth, maxWidth: "infinity", alignment: "leading" }),
];

// A row's trailing slot: its marks, which a hover swaps for its controls in the same place, so neither covers the text.
const trailing = (marks, hover) => (hover
  ? ZStack({ alignment: "trailing" }, [HStack({ spacing: 2 }, marks).hideOnHover(), HStack({ spacing: 2 }, hover)])
  : HStack({ spacing: 2 }, marks)).fixedSize().layoutPriority(2);

const hourglass = () => Image("hourglass").font(11).color("secondary").paddingHorizontal(5).paddingVertical(1);

function bell(w, on = waiting) {
  return when(() => on(w()), () => HStack({ spacing: 3 }, [
    Text(() => waitedFor(w())).font(10).monospaced().color(C.you),
    Image("bell.fill").font(10).color(C.you),
  ]).fixedSize().layoutPriority(2));
}

// The stop of the target key(); ⊗ is not tappable.
function stopMarks(key, wind) {
  const stopping = () => wind().length > 0;
  return [
    when(() => isPending(key()) || (stopping() && !overdue(wind())), hourglass),
    when(() => stopping() && overdue(wind()), () => Image("xmark.octagon").font(11).color("secondary").paddingHorizontal(5).paddingVertical(1)),
  ];
}

// What a row did last, from patrol's journal, while it is fresh; one meaning per color, as everywhere.
const NOW_SHOWN = 180;
const NOW_COLOR = { "call.denied": C.fail, say: C.claude, "session.busy": C.work };
const nowOf = (key) => {
  const n = board()?.now?.[key];
  return n && now() - n.at < NOW_SHOWN ? n : null;
};

function nowLine(key) {
  return when(() => !!nowOf(key), () => HStack({ spacing: 4 }, [
    Text(() => nowOf(key)?.text ?? "").font(10).monospaced().color(() => NOW_COLOR[nowOf(key)?.kind] ?? "secondary")
      .lineLimit(1).truncation("tail").layoutPriority(1),
    Text(() => ago(nowOf(key)?.at ?? now())).font(10).color("tertiary").fixedSize(),
  ]));
}

function line(text, font, color) {
  return HStack({ spacing: 0 }, [
    Text(text).font(font).color(color).lineLimit(3).truncation("tail"),
    Spacer({ minLength: 0 }),
  ]);
}

function patrolRow() {
  const dead = () => !!board() && !alive();
  const stopping = () => !!board()?.stop;
  const slot = () => (isPending("stop") || isPending("reload") || reloading() ? "wait"
    : starting() ? "wait"
    : !patrol() || dead() ? "start"
    : stopping() ? (overdue(winding()) ? "force" : "wait")
    : board()?.stale ? "update" : "stop");
  return VStack({ spacing: 2 }, [
    pageLit(HStack({ spacing: 4 }, [
      HStack({ spacing: 6 }, [
        dot(patrolStatus),
        Text("patrol").font(13).weight("semibold").lineLimit(1).truncation("tail").layoutPriority(1)
          .color(() => (pageKey() === "patrol" ? "primary" : "secondary")),
        mark(patrolStatus),
        ...GARAGE_MARKS.map(([kind, icon, color]) => when(() => garageN(kind) > 0, () => HStack({ spacing: 2 }, [
          Image(icon).font(11).color(color),
          Text(() => String(garageN(kind))).font(10).monospaced().weight("semibold").color(color),
        ]).fixedSize())),
        Spacer({ minLength: 0 }),
      ]).cursor("pointer").frame({ maxWidth: "infinity" }).layoutPriority(1).onTap(() => { tapPage("patrol"); go("patrol"); }),
      when(alive, () => Image(() => viewSwitch().icon).font(11).color(() => (viewSwitch().tinted ? C.you : "secondary"))
        .padding(5).cornerRadius(7).background(() => (viewSwitch().tinted ? C.you + "26" : null))
        .hoverBackground("#7f7f7f33").cursor("pointer").onTap(() => viewSwitch().run()).frame({ width: 24, height: 24 })),
      HStack({ spacing: 0 }, [
        when(() => slot() === "wait", hourglass),
        when(() => slot() === "start", () => iconButton("power", startPatrol)),
        when(() => slot() === "force", () => iconButton("xmark.octagon", () => send("stop force"))),
        when(() => slot() === "update", () => armedButton("update", "arrow.clockwise", C.you, () => send("reload"))),
        when(() => slot() === "stop" && isArmed("stop"), () => armedButton("stop", "stop.fill", C.fail, stopPatrol).layoutPriority(2)),
        when(() => slot() === "stop" && !isArmed("stop"), () => armedButton("stop", "stop.fill", C.fail, stopPatrol).showOnHover().layoutPriority(2)),
      ]).frame({ width: 24, height: 24 }),
    ]).paddingHorizontal(8).paddingVertical(5).cornerRadius(8), "patrol")
      .contextMenu(menu(() => [
        pageOpen() && { id: "page", label: "Open the page", icon: "sidebar.right", run: () => openDock("patrol") },
        patrol() && { id: "show", label: "Show the patrol workspace", icon: "terminal", run: showPatrol },
        alive() && { id: "switch", label: viewSwitch().label, icon: viewSwitch().menuIcon ?? viewSwitch().icon,
          run: () => (viewSwitch().menuRun ?? viewSwitch().run)() },
        alive() && !board()?.no_dock_page && { id: "hide", label: "Hide the Dock", icon: "xmark.rectangle", run: () => send("panel hide") },
        alive() && !stopping() && !reloading() && { id: "reload", label: updateLabel(), icon: "arrow.clockwise", run: () => send("reload") },
        alive() && !stopping() && { id: "stop", label: "Stop patrol", icon: "stop.fill", run: stopPatrol },
        (!patrol() || dead()) && !starting() && { id: "start", label: "Start patrol", icon: "power", run: startPatrol },
        alive() && stopping() && { id: "force", label: "Force stop", icon: "xmark.octagon", danger: true, run: () => send("stop force") },
        patrol() && { id: "log-sep", divider: true },
        patrol() && { id: "log", label: "Open the patrol log", icon: "doc.text", run: () => openFile("patrol.log", ROOT + "/.run/patrol.log") },
      ])),
    ForEach({ items: patrolEntries, key: (e) => e.key }, (e) => renderRow(patrolSubRow, e)),
    when(() => !!noticeText(), () => line(noticeText, 10, C.fail).paddingHorizontal(8)),
  ]).frame({ maxWidth: "infinity" });
}

// The browser row only selects its workspace: openTerminal() would focus the shell tab there instead of the browser one.
const PATROL_TAPS = {
  terminal: () => { showPatrol(); if (!bridge()) { tapPage("patrol"); pick("patrol"); } },
  browser: (id) => cmuxCall("workspace.select", { workspace_id: id }),
};
const PATROL_CLOSES = {
  browser: closeWorkspace,
};

function patrolSubRow(e) {
  const close = PATROL_CLOSES[e().type];
  return subRow({
    rowKey: e().key,
    label: () => e().label,
    ws: () => e().ws,
    tap: () => { tapTerm(e().key); PATROL_TAPS[e().type](e().ws.id); },
    hover: close && [closeButton(() => close(e().ws.id))],
  });
}

// sub is the row's second line: the id, its status word in the row's color, then tail.
// fold cuts a long sub at its head, never the status word or the tail.
// A × that shows while its row is hovered.
const closeButton = (run) => Image("xmark").font(9).weight("semibold").color("secondary").padding(3).cornerRadius(9)
  .hoverBackground("#7f7f7f4a").showOnHover().onTap(run);

// hover holds the controls a hover shows in place of the marks.
function sessionRow({ rowKey, dot: color, title, lines = 1, sub, status, tail = () => "", extra = () => "", indent = () => 0, fold, tap, doubleTap, marks, hover, items, now: nowKey, kind = "terminal" }) {
  const name = Text(title).font(13).color("primary").lineLimit(lines).truncation("tail").marquee();
  const row = HStack({ spacing: 6, alignment: "top" }, [
    Circle({ size: 9 }).fill(color).paddingVertical(3),
    VStack({ alignment: "leading", spacing: 1 }, [
      name,
      ...(sub ? [when(() => !!(sub() || status() || tail()), () => HStack({ spacing: 0 }, [
        Text(sub).font(11).monospaced().color("secondary").lineLimit(1).truncation(fold ? "head" : "tail"),
        HStack({ spacing: 0 }, [
          when(() => !!status(), () => Text(() => (sub() ? " · " : "") + status()).font(11).weight("semibold").color(color).lineLimit(1)),
          when(() => !!tail(), () => Text(tail).font(11).color("secondary").lineLimit(1)),
        ]).fixedSize().layoutPriority(2),
      ]))] : []),
      when(() => !!extra(), () => Text(extra).font(10).color("secondary").lineLimit(1).truncation("tail")),
      ...(nowKey ? [nowLine(nowKey)] : []),
    ]).layoutPriority(1).frame({ maxWidth: "infinity", alignment: "leading" }),
    trailing(marks, hover),
  ]);
  const padded = row.paddingLeading(() => 8 + indent()).paddingTrailing(8).paddingVertical(5).cornerRadius(8);
  const box = (kind === "page" ? pageLit(padded, rowKey)
    : kind === "both" ? pageLit(padded.background(litBackground(rowKey)), rowKey)
    : padded.background(litBackground(rowKey)).hoverBackground("#7f7f7f1f"))
    .cursor("pointer").frame({ maxWidth: "infinity" }).onTap(tap).contextMenu(menu(items));
  return doubleTap ? box.onDoubleTap(doubleTap) : box;
}

const INDENT = 4;

// What a published row or its menu item a does: the one of route, copy, url and command it holds. A part is never lit.
function runAction(row, a) {
  if (a.route) {
    if (row.shape !== "part") tapPage(row.key);
    return go(a.route);
  }
  if (a.copy) return copy(a.copy);
  if (a.url) return send("open " + a.url);
  return send(a.command);
}

// A workspace's own row opens its terminal and, out of Bridge, its page beside it.
function tapPublished(row) {
  if (!row.ws) return runAction(row, row);
  tapTerm(row.key);
  openTerminal(row.ws);
  if (row.route && !bridge()) { tapPage(row.key); pick(row.route); }
}

const numbered = (list) => (list ?? []).map((x, i) => ({ ...x, id: (x.kind ?? "") + i }));
const toneOf = (x) => featureTone(x.tone, C);
const indentOf = (row) => INDENT * (row.level ?? 0);

const SIGNS = { held: ["exclamationmark.triangle", C.fail], asks: ["questionmark.circle", C.you], work: ["gearshape", C.work],
  paused: ["pause.circle", C.idle], queued: ["tray", C.idle] };
const MENU_ICONS = { pause: "pause.fill", play: "play.fill", terminal: "terminal" };

// A command waits for the new patrol while a reload is queued or running, so its item is not offered.
const publishedMenu = (e) => () => numbered(e().menu).filter((a) => !a.command || !reloading()).map((a) => ({ id: a.id, label: a.label,
  icon: MENU_ICONS[a.icon] ?? (a.copy ? "doc.on.doc" : a.route ? "doc.text" : ""), run: () => runAction(e(), a) }));

// Empty marks take room in cmux, so a row without a workspace has none; rowId redraws a row that gains or loses one.
const boundMarks = (e) => (e().workspace ? [bell(() => e().bellWs ?? {}), ...stopMarks(() => e().workspace?.stop, () => e().wind ?? [])] : []);
const boundSlot = (e) => (e().workspace ? [trailing(boundMarks(e))] : []);
const rowId = (row) => row.key + (row.workspace ? "+" : "");

const rightWords = (e, style) => ForEach({ items: () => numbered(e().right), key: (w) => w.id },
  (w) => style(Text(() => w().text)).color(() => toneOf(w())).lineLimit(1).fixedSize());
const strongWord = (text) => text.font(11).weight("semibold");

// A feature's heading: its signs after the text, small words on the right, a second line in its tone.
const leaderShape = (e) => pageLit(VStack({ alignment: "leading", spacing: 1 }, [
  HStack({ spacing: 6 }, [
    dot(() => ({ color: toneOf(e()) })),
    Text(() => e().text).font(13).weight("semibold").lineLimit(1).fixedSize().layoutPriority(2).color("primary"),
    ForEach({ items: () => numbered(e().signs), key: (s) => s.id },
      (s) => mark(() => ({ icon: SIGNS[s().kind]?.[0] ?? "", color: SIGNS[s().kind]?.[1] ?? C.idle, count: s().count }))),
    Spacer({ minLength: 0 }),
    rightWords(e, (text) => text.font(10)),
    ...boundSlot(e),
  ]),
  when(() => !!e().sub, () => Text(() => e().sub).font(10).monospaced().color(() => toneOf(e()))
    .lineLimit(1).truncation("tail").paddingLeading(15)),
]).paddingLeading(() => 8 + indentOf(e())).paddingTrailing(8).paddingVertical(5).cornerRadius(8), e().key);

// A bare text whose color is its pace, its words on the right one over another.
const PACE = { you: C.you, idle: "secondary" };
const taskShape = (e) => pageLit(HStack({ spacing: 6 }, [
  Text(() => e().text).font(13).color(() => PACE[e().tone] ?? "primary").lineLimit(1).fixedSize().layoutPriority(1),
  Spacer({ minLength: 0 }),
  when(() => (e().right ?? []).length > 0, () => VStack({ alignment: "trailing", spacing: 1 }, [rightWords(e, strongWord)])
    .fixedSize().layoutPriority(2)),
  ...boundSlot(e),
]).paddingLeading(() => 8 + indentOf(e())).paddingTrailing(8).paddingVertical(5).cornerRadius(8), e().key);

// A row under the one above it, its status and second line in one; semibold while its own page is open.
const partShape = (e) => HStack({ spacing: 6 }, [
  Text("↳").font(11).color("tertiary").fixedSize(),
  ...litText(() => e().text, 12, () => litPage() === e().route, 1, 90),
  HStack({ spacing: 0 }, [when(() => !!(e().status || e().sub), () => Text(() => [e().status, e().sub].filter(Boolean).join(" · "))
    .font(11).weight("semibold").color(() => toneOf(e())).lineLimit(1).truncation("tail"))]).layoutPriority(2),
  ...boundSlot(e),
]).paddingLeading(() => 11 + indentOf(e())).paddingTrailing(8).paddingVertical(3).cornerRadius(8).hoverBackground("#7f7f7f1f");

const SHAPES = { leader: leaderShape, task: taskShape, part: partShape };

// A row a feature publishes (SidebarRow in app/internal/features/row.go): a workspace's own row, one of SHAPES, else the plain one.
function publishedRow(e) {
  const tap = () => tapPublished(e());
  const items = publishedMenu(e);
  if (e().ws) {
    const marks = e().workspace.stop ? stopMarks(() => e().workspace?.stop, () => e().wind ?? []) : [];
    return subRow({ rowKey: e().key, label: () => e().text, ws: () => e().ws, indent: () => indentOf(e()), tap, marks, items });
  }
  const shape = SHAPES[e().shape];
  if (shape) return shape(e).frame({ maxWidth: "infinity" }).cursor("pointer").onTap(tap).contextMenu(menu(items));
  return sessionRow({
    rowKey: e().key,
    kind: "page",
    dot: () => toneOf(e()),
    title: () => e().text,
    indent: () => indentOf(e()),
    sub: () => e().sub ?? "",
    status: () => e().status ?? "",
    tap,
    marks: [HStack({ spacing: 6 }, [
      ForEach({ items: () => numbered(e().marks), key: (m) => m.id }, (m) => (m().kind === "count"
        ? Text(() => String(m().count ?? 0)).font(10).monospaced().weight("semibold").color(() => toneOf(m())).fixedSize()
        : mark(() => ({ color: toneOf(m()), icon: m().tone === "fail" ? "xmark" : "checkmark", count: m().count })))),
      rightWords(e, strongWord),
    ]), ...boundMarks(e)],
    items,
  });
}

function chatRow(e) {
  const w = () => e().ws;
  return sessionRow({
    rowKey: e().key,
    dot: () => (waiting(w()) ? C.you : busy(w()) ? C.work : C.idle),
    title: () => chatTitle(e(), w()),
    now: e().name,
    tap: () => {
      tapTerm(e().key);
      openTerminal(w());
      if (bridge()) return;
      if (!e().name.startsWith("chat-agent-")) return pick("chats");
      go("patrol/feature/team/" + e().name.slice("chat-agent-".length));
    },
    marks: [bell(w), when(() => isPending(e().name), hourglass)],
    items: () => [{ id: "park", label: "Park for later", icon: "pause.fill", run: () => send("park " + e().name) }],
  });
}

// Both headers are plain labels: Chats' rows live on the foreman's page, Workspaces' on no page.
function sectionRow(e) {
  const workspaces = e().id === "workspaces";
  return HStack({ spacing: 6 }, [
    Text(e().label).font(12).weight("semibold").color("secondary").lineLimit(1),
    Spacer({ minLength: 0 }),
    ...(workspaces ? [iconButton("plus", () => cmuxCall("workspace.create", { cwd: ROOT, focus: true }))] : []),
  ]).paddingHorizontal(8).paddingVertical(4).cornerRadius(8).frame({ maxWidth: "infinity" });
}

const shortDir = (d) => (ROOT_PARENT && (d ?? "").startsWith(ROOT_PARENT + "/") ? d.slice(ROOT_PARENT.length + 1) : d ?? "").replace(/\/\.claude\/worktrees\//, " ⎇ ");
const agentColor = (a) => (a?.status === "needs_input" ? C.you : a?.status === "working" ? C.work : C.idle);
const AGENT_RANK = { needs_input: 0, working: 1 };
const AGENT_WORD = { needs_input: "asks you", working: "working" };
// The agent that wants the most from you: asking, then working, then idle.
const urgentAgent = (w) => (w.agents ?? []).filter((a) => a.status !== "ended")
  .sort((x, y) => (AGENT_RANK[x.status] ?? 2) - (AGENT_RANK[y.status] ?? 2))[0];
const lastSegment = (d) => (d ?? "").replace(/\/+$/, "").split("/").pop();
// cmux names a plain terminal by its path.
const workspaceTitle = (w) => {
  const t = w.title ?? "";
  const cmd = /^[\/~][^>]*> (.+)$/.exec(t)?.[1].trim();
  if (cmd) return cmd;
  return /^[\/~]/.test(t) || t === w.directory ? lastSegment(w.directory || t) || t : t;
};

// The worktree holding dir, the longest path winning.
function worktreeOf(dir, list) {
  if (!dir) return null;
  let best = null;
  for (const wt of list) {
    if ((dir === wt.path || dir.startsWith(wt.path + "/")) && (!best || wt.path.length > best.path.length)) best = wt;
  }
  return best;
}

// The owner's kind, row label and page route; empty for a worktree with only a devkube lease.
function worktreeLink(wt) {
  switch (wt.owner) {
    case "part": return { kind: "part", label: wt.task + " · part " + wt.ref, route: "task/" + wt.task + "/part/" + wt.ref };
    case "task": return { kind: "task", label: wt.ref, route: "task/" + wt.ref };
    case "issue": return { kind: "issue", label: "#" + wt.ref, route: "issues/issue/" + wt.ref };
    case "review": return { kind: "review", label: "review " + wt.ref, route: "reviews/" + wt.ref };
    default: return { kind: "", label: "", route: "" };
  }
}

// The folder Sync takes: an exact entry of the board's `syncs`, as a part's worktree sits inside its checkout.
function syncTarget(syncs, dir) {
  const d = (dir ?? "").replace(/\/+$/, "");
  return d && (syncs ?? []).includes(d) ? d : null;
}

const GROUP_INDENT = 12;

// A workspace row holds its tab rows, so a tab showing up moves no row of the drag list.
function workspaceRow(e) {
  const w = () => e().ws;
  const indent = e().group ? GROUP_INDENT : 0;
  const a = () => urgentAgent(w());
  const tabs = () => (w().tabs ?? []).filter(isTab).length;
  const wt = () => (alive() ? worktreeOf(w().directory, board()?.worktrees ?? []) : null);
  const sync = () => syncTarget(board()?.syncs, w().directory);
  const syncAct = () => (sync() && board()?.actions?.[sync()]) || null;
  const syncing = () => !!sync() && (isPending(sync()) || ["queued", "running"].includes(syncAct()?.state));
  const row = sessionRow({
    rowKey: e().key,
    dot: () => agentColor(a()),
    title: () => workspaceTitle(w()),
    sub: () => shortDir(w().directory),
    extra: () => [wt() && worktreeLink(wt()).label, wt()?.devkube && "devkube " + wt().devkube].filter(Boolean).join(" · "),
    fold: true,
    status: () => (syncing() ? "syncing" : a() ? AGENT_WORD[a().status] ?? "idle" : ""),
    tail: () => [a()?.sinceEpoch ? ago(a().sinceEpoch) : "", tabs() > 1 ? tabs() + " tabs" : ""].filter(Boolean).map((x) => " · " + x).join(""),
    indent: () => indent,
    kind: "both",
    tap: () => { tapTerm(e().key); openTerminal(w()); },
    doubleTap: () => setEditingId(w().id),
    marks: [bell(w), when(() => !!w().pinned, () => Image("pin.fill").font(9).color("tertiary").paddingVertical(3))],
    hover: [closeButton(() => closeWorkspace(w().id))],
    items: () => [
      { id: "rename", label: "Rename", icon: "pencil", run: () => setEditingId(w().id) },
      { id: "pin", label: w().pinned ? "Unpin" : "Pin", icon: "pin",
        run: () => cmuxCall("workspace.action", { action: w().pinned ? "unpin" : "pin", workspace_id: w().id }) },
      w().unread > 0 && { id: "read", label: "Mark read", icon: "doc.on.doc", run: () => cmuxCall("workspace.action", { action: "mark_read", workspace_id: w().id }) },
      w().directory && { id: "copy", label: "Copy path", icon: "doc.on.doc", run: () => copy(w().directory) },
      { id: "browser", label: "New browser tab", icon: "globe",
        run: () => cmuxCall("surface.create", { type: "browser", workspace_id: w().id, focus: true }) },
      { id: "group-sep", divider: true },
      { id: "new-group", label: "New group", run: () => setGroupingId(w().id) },
      ...(data.groups() ?? []).filter((g) => g.id !== e().group).map((g) => ({ id: "move:" + g.id, label: "Move to " + g.name,
        run: () => cmuxCall("workspace.group.add", { group_id: g.id, workspace_id: w().id }) })),
      e().group && { id: "ungroup", label: "Ungroup", run: () => cmuxCall("workspace.group.remove", { workspace_id: w().id }) },
      wt() && worktreeLink(wt()).route && { id: "open", label: "Open " + worktreeLink(wt()).kind, icon: "doc.text", run: () => go(worktreeLink(wt()).route) },
      alive() && sync() && { id: "sync", label: "Sync", icon: "arrow.triangle.2.circlepath", run: () => send("repo-sync " + sync()) },
      { id: "close-sep", divider: true },
      { id: "close", label: "Close", icon: "xmark.rectangle", danger: true, run: () => closeWorkspace(w().id) },
    ],
  });
  return VStack({ spacing: 2 }, [row, VStack({ spacing: 2 }, [ForEach({ items: () => e().tabs ?? [], key: (t) => t.key }, tabRow)]).paddingLeading(indent)]);
}

function groupRow(e) {
  const toggle = () => {
    const shut = !e().collapsed;
    collapseOverride[e().id] = shut;
    bump();
    cmuxCall(shut ? "workspace.group.collapse" : "workspace.group.expand", { group_id: e().id });
  };
  return HStack({ spacing: 2 }, [
    Image(() => (e().collapsed ? "chevron.right" : "chevron.down")).font(10).color("secondary").padding(4).cornerRadius(6)
      .hoverBackground("#7f7f7f33").cursor("pointer").onTap(toggle),
    Text(() => e().name).font(12).weight("semibold").color("secondary").lineLimit(1),
    Spacer({ minLength: 0 }),
  ]).paddingHorizontal(4).paddingVertical(2).cornerRadius(8).frame({ maxWidth: "infinity" })
    .contextMenu(menu(() => [
      { id: "toggle", label: e().collapsed ? "Expand" : "Collapse", run: toggle },
      { id: "ungroup", label: "Ungroup", run: () => cmuxCall("workspace.group.action", { group_id: e().id, action: "ungroup" }) },
    ]));
}

function newGroupRow(e) {
  return fieldRow(() => "", "Group name", (name) => {
    if (name) cmuxCall("workspace.group.create", { name, child_workspace_ids: JSON.stringify([e().id]) });
    setGroupingId(null);
  }, () => setGroupingId(null));
}

// A field in a row's place: Return commits, Escape cancels.
function fieldRow(value, placeholder, submit, cancel) {
  return HStack({ spacing: 6 }, [
    TextField(value, { placeholder, onSubmit: (t) => submit((t ?? "").trim()), onCancel: cancel }).font(13),
  ]).paddingHorizontal(8).paddingVertical(5).cornerRadius(8).background("#7f7f7f3d").frame({ maxWidth: "infinity" });
}

function editRow(e) {
  return fieldRow(() => e().title, "Workspace name", (title) => {
    cmuxCall("workspace.action", title ? { action: "rename", workspace_id: e().id, title } : { action: "clear_name", workspace_id: e().id });
    setEditingId(null);
  }, () => setEditingId(null));
}

// A tab of a workspace with several slides out while open or when its agent asks you; the tab on screen is lit.
function tabRow(e) {
  const row = HStack({ spacing: 6 }, [
    Text("↳").font(11).color("tertiary").fixedSize(),
    Circle({ size: 7 }).fill(() => agentColor(e().agent)),
    ...litText(() => e().title, 12, () => e().active),
    trailing([
      when(() => !!AGENT_WORD[e().agent?.status], () => Text(() => AGENT_WORD[e().agent?.status]).font(11).weight("semibold")
        .color(() => agentColor(e().agent)).lineLimit(1)),
      bell(() => ({ agents: e().agent ? [e().agent] : [] }), (x) => x.agents[0]?.status === "needs_input"),
    ], [closeButton(() => cmuxCall("surface.close", { surface_id: e().surface }))]),
  ]);
  return row
    .paddingLeading(11).paddingTrailing(8).paddingVertical(3).cornerRadius(8)
    .hoverBackground("#7f7f7f1f").frame({ maxWidth: "infinity" }).cursor("pointer")
    .onTap(() => {
      tapTerm("o:" + e().ws);
      openTerminal({ id: e().ws }, e().surface);
    });
}

// A workspace under the row it belongs to; the one on screen is lit.
function subRow({ rowKey, label, ws, indent = () => INDENT, tap, marks = [], hover, items }) {
  const a = () => urgentAgent(ws());
  const row = HStack({ spacing: 6 }, [
    Text("↳").font(11).color("tertiary").fixedSize(),
    Circle({ size: 7 }).fill(() => agentColor(a())),
    ...litText(label, 12, () => terminalKey() === rowKey),
    trailing([
      when(() => !!AGENT_WORD[a()?.status], () => Text(() => AGENT_WORD[a()?.status]).font(11).weight("semibold")
        .color(() => agentColor(a())).lineLimit(1)),
      bell(ws),
      ...marks,
    ], hover),
  ]).paddingLeading(() => 11 + indent()).paddingTrailing(8).paddingVertical(3).cornerRadius(8).background(litBackground(rowKey))
    .hoverBackground("#7f7f7f1f").frame({ maxWidth: "infinity" }).cursor("pointer").onTap(tap);
  return items ? row.contextMenu(menu(items)) : row;
}

const WORKSPACE_ROWS = { workspace: workspaceRow, edit: editRow, group: groupRow, newgroup: newGroupRow };

sidebar(() => {
  flushReports();
  return VStack({ spacing: 4 }, [
    patrolRow(),
    when(alive, Divider),
    VStack({ spacing: 4 }, [ForEach({ items: entries, key: rowId },(e) => renderRow(publishedRow, e))]),
    when(() => chatEntries().length > 0, () => VStack({ spacing: 4 }, [
      Divider(),
      sectionRow(() => CHATS_ROW),
      ForEach({ items: chatEntries, key: (e) => e.key }, (e) => renderRow(chatRow, e)),
    ])),
    when(() => pinnedEntries().length > 0, () => VStack({ spacing: 4 }, [
      Divider(),
      sectionRow(() => ({ label: "Features" })),
      ForEach({ items: pinnedEntries, key: rowId }, (r) => renderRow(publishedRow, r)),
    ])),
    when(() => featureBlocks().length > 0, () => VStack({ spacing: 4 }, [
      ForEach({ items: featureBlocks, key: (g) => g.feature }, (g) => VStack({ spacing: 4 }, [
        Divider(),
        sectionRow(() => ({ label: g().feature })),
        ForEach({ items: () => g().rows, key: rowId }, (r) => renderRow(publishedRow, r)),
      ])),
    ])),
    Divider(),
    sectionRow(() => WORKSPACES_ROW),
    Reorderable({ items: workspaceEntries, key: (e) => e.key + (e.group ? "@" + e.group : ""), spacing: 4, onMove: moveWorkspace },
      (e) => renderRow((x) => (x().type === "workspace" ? workspaceRow(x) : WORKSPACE_ROWS[x().type](x).fixed()), e)),
  ]).padding(6);
});
