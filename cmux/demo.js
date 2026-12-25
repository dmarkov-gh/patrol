// A fake cmux and patrol board for the sidebar: `patrol sidebar demo` wraps patrol.js in it, and the sidebar tests run
// patrol.js on it. Commands the sidebar sends change the fake state as cmux and patrol would.

function patrolDemo(signal) {
  const intake = (role, on) => ({ label: on ? "Stop intake" : "Start intake", icon: on ? "pause" : "play", command: "intake " + role + (on ? " off" : " on") });
  const leader = (role, feature, text, more) => ({ feature, key: "l:" + role, shape: "leader", text, route: feature, menu: [intake(role, true)], ...more });
  const task = (key, tone, more) => ({ feature: "tasks", key: "t:" + key, shape: "task", level: 1, tone, text: key, route: "task/" + key,
    menu: [{ label: "Copy " + key, copy: key }, { label: "Open in Jira", url: "https://jira.example/browse/" + key }], workspace: { stop: key }, ...more });
  // on_page is the demo's own: the row shows only while that route or a page under it is open.
  const part = (key, id, text, tone, status, repo, more) => ({ feature: "tasks", key: "p:" + id, shape: "part", level: 1, tone, text, status,
    route: "task/" + key + "/part/" + id, menu: [{ label: "Open in a terminal", icon: "terminal", command: "console " + key + " " + repo + " " + key }], ...more });
  const board = {
    dashboard: true, surface: "S-patrol", page: "tasks", state: "idle",
    sessions: [{ name: "chat-1", kind: "chat", workspace: "W-chat", surface: "S-chat" }],
    features: [
      leader("steward", "issues", "Issues", { tone: "you", signs: [{ kind: "asks", count: 4 }, { kind: "queued", count: 2 }], sub: "#101 #102 #103 +1" }),
      leader("foreman", "tasks", "Tasks", { tone: "work", signs: [{ kind: "work", count: 2 }], lit: ["tasks", "chats", "task"] }),
      task("DEMO-101", "you", { right: [{ text: "asks you", tone: "you" }],
        workspace: { id: "W-planner", mode: "bell", stop: "DEMO-101", surface: "S-planner" } }),
      task("DEMO-102", "work"),
      part("DEMO-102", 7, "gateway", "work", "code", "shop/gateway", { on_page: "task/DEMO-102" }),
      part("DEMO-102", 8, "notifier", "you", "review", "shop/notifier"),
      part("DEMO-102", 9, "deploy", "done", "merged", "ops/deploy", { on_page: "task/DEMO-102" }),
      task("DEMO-103", "idle"),
      leader("inspector", "reviews", "Reviews", { tone: "you", signs: [{ kind: "asks", count: 1 }],
        right: [{ text: "1 new", tone: "you" }, { text: "1 auto", tone: "claude" }] }),
      { feature: "issues", tone: "done", text: "issues", key: "pin:1", right: [{ text: "ready", tone: "done" }], route: "patrol/feature/issues",
        entry: true },
      { feature: "sample", tone: "fail", text: "Export worker", key: "pin:2", right: [{ text: "not ready", tone: "fail" }],
        route: "patrol/feature/sample", entry: true },
      { feature: "sample", tone: "done", text: "sample-nightly-report-exporter", key: "pin:3", right: [{ text: "ready", tone: "done" }],
        route: "patrol/feature/sample", entry: true },
      { feature: "sample", tone: "you", text: "Nightly copy to the backup", key: "pin:4", marks: [{ kind: "count", tone: "you", count: 12 }],
        sub: "12 notes left, 2 failed", route: "patrol/feature/sample", entry: true },
      { feature: "reviews", tone: "you", text: "Add tags to the catalog export", key: "r:41", level: 1, sub: "!1501 catalog", status: "new",
        route: "reviews/41", menu: [{ label: "Copy 41", copy: "41" }] },
      { feature: "reviews", tone: "claude", text: "Bump the Node image", key: "r:42", level: 1, sub: "!1502 web", status: "reviewing",
        route: "reviews/42", menu: [{ label: "Copy 42", copy: "42" }] },
      { feature: "dotfiles", tone: "you", text: "2 files changed by hand", command: "show patrol/feature/dotfiles", key: "f:dotfiles:#0" },
      { feature: "backups", tone: "work", text: "Copying the notes", key: "f:backups:notes", level: 1,
        marks: [{ kind: "count", tone: "you", count: 12 }, { kind: "mark", tone: "fail", count: 2 }], right: [{ text: "40%", tone: "work" }],
        sub: "notes to the disk", status: "copying", route: "patrol/feature/backups",
        menu: [{ label: "Copy the path", copy: "/backups/notes" }, { label: "Open the page", route: "patrol/feature/backups" },
          { label: "Open the docs", url: "https://docs.example/backups" }, { label: "Run now", command: "backups-run" }] },
    ],
  };
  const under = (route, page) => page === route || (page ?? "").startsWith(route + "/");
  const shown = (b) => (b.features ?? []).filter((r) => !r.on_page || under(r.on_page, b.page))
    .map((r) => ({ ...r, on_page: undefined }));
  // The patrol workspace's focused tab; the Bridge tab S-bridge exists while bridge_tab is set.
  let focused = "S-patrol";
  const tab = (surfaceId, type) => ({ surfaceId, title: "patrol", type, focused: surfaceId === focused });
  const patrolWs = (b) => ({ id: "W-patrol", title: "patrol", description: JSON.stringify({ name: "patrol", ...b, features: shown(b) }), directory: "/demo/patrol",
    tabs: [tab("S-patrol", "terminal"), ...(b.bridge_tab ? [tab("S-bridge", "browser")] : [])] });
  const others = [
    { id: "W-planner", title: "DEMO-101", directory: "/demo/patrol", selected: true,
      tabs: [{ surfaceId: "S-planner", title: "DEMO-101", type: "terminal", focused: true }],
      agents: [{ status: "needs_input", surfaceId: "S-planner", sinceEpoch: 0, title: "/task-start DEMO-101" }] },
    { id: "W-term", title: "~/projects/patrol", directory: "/demo/patrol", tabs: [{ surfaceId: "S-term", title: "zsh", type: "terminal" }] },
    { id: "W-tree", title: "DEMO-102 shop/gateway", directory: "/demo/repos/shop/gateway/.claude/worktrees/DEMO-102",
      tabs: [{ surfaceId: "S-tree1", title: "claude", type: "terminal" }, { surfaceId: "S-tree2", title: "make test", type: "terminal" }],
      agents: [{ status: "working", surfaceId: "S-tree1", sinceEpoch: 0, title: "fix the retry test" }] },
    { id: "W-chat", title: "chat", directory: "/demo/patrol", tabs: [{ surfaceId: "S-chat", title: "claude", type: "terminal" }],
      agents: [{ status: "idle", surfaceId: "S-chat", title: "How does the search index work?" }] },
    { id: "W-browser", title: "patrol browser", directory: "/demo/patrol",
      tabs: [{ surfaceId: "S-browser1", title: "zsh", type: "terminal" }, { surfaceId: "S-browser2", title: "preview", type: "browser" }] },
  ];
  const [workspaces, setWorkspaces] = signal([patrolWs(board), ...others]);
  const [groups, setGroups] = signal([]);
  const calls = [];
  const failing = new Set();
  let made = 0;

  const publish = () => setWorkspaces([{ ...patrolWs(board), selected: workspaces()[0]?.selected }, ...workspaces().slice(1)]);
  const edit = (id, f) => setWorkspaces(workspaces().map((w) => (w.id === id ? f(w) : w)));
  const select = (id) => setWorkspaces(workspaces().map((w) => ({ ...w, selected: w.id === id })));

  // A leader with intake off keeps its row alone; its words and its block's rows come back with the intake.
  const off = {};
  function setIntake(role, on) {
    const head = board.features.find((r) => r.key === "l:" + role);
    if (!head || on === !off[role]) return;
    const inBlock = (r) => !r.entry && r.feature === head.feature && r !== head;
    const signs = (head.signs ?? []).filter((s) => s.kind !== "paused");
    const calm = !signs.some((s) => s.kind !== "queued");
    const row = { ...head, menu: [intake(role, on)], signs: !on && calm ? [{ kind: "paused" }, ...signs] : signs, right: on ? off[role].right : undefined };
    const rows = on ? off[role].rows : [];
    off[role] = on ? undefined : { right: head.right, rows: board.features.filter(inBlock) };
    board.features = board.features.filter((r) => !inBlock(r)).flatMap((r) => (r === head ? [row, ...rows] : [r]));
  }
  const pace = (key, from, to) => {
    board.features = board.features.map((r) => (r.key === "t:" + key && r.tone === from ? { ...r, tone: to } : r));
  };

  function closeBridge() {
    board.bridge_tab = false;
    delete board.bridge_surface;
    focused = "S-patrol";
  }

  function line(text) {
    const [cmd, ...rest] = text.trim().split(" ");
    const arg = rest.join(" ");
    switch (cmd) {
      case "show": board.page = arg; break;
      case "bridge":
        board.bridge_tab = true;
        board.bridge_surface = "S-bridge";
        board.no_dock_page = true;
        if (arg) board.page = decodeURIComponent(arg);
        focused = "S-bridge";
        select("W-patrol");
        break;
      case "lookout":
        board.no_dock_page = false;
        closeBridge();
        if (arg) board.page = decodeURIComponent(arg);
        break;
      case "panel":
        board.no_dock_page = arg === "hide";
        if (arg === "dock") closeBridge();
        break;
      case "intake": setIntake(rest[0], rest[1] === "on"); break;
      case "stop": pace(arg, "work", "idle"); break;
      case "task-resume": pace(arg, "idle", "work"); break;
      default: return;
    }
    publish();
  }

  function cmux(method, params = {}) {
    calls.push({ method, params });
    if (typeof log === "function") log("demo " + method + " " + JSON.stringify(params));
    if (failing.has(method)) throw new Error("demo: " + method);
    switch (method) {
      case "workspace.select": select(params.workspace_id); break;
      case "surface.focus":
        if (params.workspace_id !== "W-patrol") break;
        focused = params.surface_id;
        edit("W-patrol", (w) => ({ ...w, tabs: w.tabs.map((t) => ({ ...t, focused: t.surfaceId === focused })) }));
        break;
      case "surface.send_text": line(params.text ?? ""); break;
      case "workspace.close": setWorkspaces(workspaces().filter((w) => w.id !== params.workspace_id)); break;
      case "surface.close":
        setWorkspaces(workspaces().map((w) => ({ ...w, tabs: (w.tabs ?? []).filter((t) => t.surfaceId !== params.surface_id) })));
        break;
      case "workspace.reorder_many": {
        const order = JSON.parse(params.workspace_ids);
        setWorkspaces([...workspaces()].sort((a, b) => order.indexOf(a.id) - order.indexOf(b.id)));
        break;
      }
      case "workspace.create": {
        made += 1;
        const w = { id: "W-new" + made, title: params.title ?? params.cwd, directory: params.cwd, tabs: [{ surfaceId: "S-new" + made, title: "zsh", type: "terminal" }] };
        setWorkspaces([...workspaces().map((x) => ({ ...x, selected: false })), { ...w, selected: !!params.focus }]);
        break;
      }
      case "workspace.group.create": {
        made += 1;
        const members = JSON.parse(params.child_workspace_ids ?? "[]");
        setGroups([...groups(), { id: "G-new" + made, name: params.name, collapsed: false }]);
        setWorkspaces(workspaces().map((w) => (members.includes(w.id) ? { ...w, group: "G-new" + made } : w)));
        break;
      }
      case "workspace.group.add": edit(params.workspace_id, (w) => ({ ...w, group: params.group_id })); break;
      case "workspace.group.remove": edit(params.workspace_id, (w) => ({ ...w, group: undefined })); break;
      case "workspace.group.collapse":
      case "workspace.group.expand":
        setGroups(groups().map((g) => (g.id === params.group_id ? { ...g, collapsed: method.endsWith("collapse") } : g)));
        break;
      case "workspace.group.action":
        if (params.action === "ungroup") {
          setWorkspaces(workspaces().map((w) => (w.group === params.group_id ? { ...w, group: undefined } : w)));
          setGroups(groups().filter((g) => g.id !== params.group_id));
        }
        break;
      case "workspace.action": {
        const { action, workspace_id: id, title, description } = params;
        if (action === "set-description") edit(id, (w) => ({ ...w, description }));
        if (action === "rename") edit(id, (w) => ({ ...w, title }));
        if (action === "clear_name") edit(id, (w) => ({ ...w, title: w.directory }));
        if (action === "pin" || action === "unpin") edit(id, (w) => ({ ...w, pinned: action === "pin" }));
        if (action === "mark_read") edit(id, (w) => ({ ...w, unread: 0 }));
        break;
      }
    }
  }

  // fail makes a cmux method throw; corrupt publishes a board that does not parse.
  const fail = (method) => failing.add(method);
  const corrupt = () => setWorkspaces([{ ...patrolWs(board), description: '{"name":"patrol",' }, ...workspaces().slice(1)]);

  return { board, calls, publish, fail, corrupt, data: { workspaces, groups }, cmux, clipboard: { write: () => true } };
}
