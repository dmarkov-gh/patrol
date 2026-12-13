"use strict";
// A stand-in for cmux's sidebar runtime in tests: its host bridge and builder names, rebuilt whole on every change.
(function () {
  const g = globalThis;
  const store = {};
  const handlers = {};
  let nextId = 1;
  let ops = [];
  let mount = null;
  let opts = null;

  const flush = () => {
    if (ops.length === 0) return;
    const batch = ops;
    ops = [];
    __host_applyOps(JSON.stringify(batch));
  };
  const read = (v) => (typeof v === "function" ? v() : v);
  const prop = (id, key, value) => ops.push({ op: "update", id, key, value: read(value) ?? null });
  const ids = (children) => [].concat(children ?? []).flat(Infinity).filter((c) => c && c.__nodeId).map((c) => c.__nodeId);

  function node(type, props, children) {
    const id = "n" + nextId++;
    ops.push({ op: "create", id, type });
    const h = { __nodeId: id };
    h.frame = (spec) => { for (const k of Object.keys(read(spec) ?? {})) prop(id, k, read(spec)[k]); return self; };
    h.padding = (v) => { prop(id, "padding", v ?? true); return self; };
    h.onTap = (fn) => { handlers[id] = { ...handlers[id], tap: fn }; prop(id, "tappable", true); return self; };
    h.onDoubleTap = (fn) => { handlers[id] = { ...handlers[id], doubletap: fn }; prop(id, "doubleTappable", true); return self; };
    for (const k of Object.keys(props ?? {})) {
      if (k === "onTap") h.onTap(props[k]);
      else prop(id, k, props[k]);
    }
    if (children !== undefined) ops.push({ op: "children", id, children: ids(children) });
    // Any other modifier is ignored, so a view the tests do not look at still builds.
    const self = new Proxy(h, { get: (t, k) => (k in t || typeof k !== "string" || k === "toJSON" ? t[k] : () => self) });
    return self;
  }
  const container = (type) => (a, b) => (Array.isArray(a) || a?.__nodeId ? node(type, {}, a) : node(type, a, b ?? []));

  g.VStack = container("vstack");
  g.HStack = container("hstack");
  g.ZStack = container("zstack");
  g.Text = (text, props) => node("text", { ...props, text });
  g.Spacer = (props) => node("spacer", props);
  g.Circle = (props) => node("circle", props);
  g.Divider = (props) => node("divider", props);
  g.Image = (systemName, props) => node("image", { ...props, systemName });
  g.Button = (label, action) => {
    const h = node("button", { text: label });
    handlers[h.__nodeId] = { tap: action };
    return h;
  };
  g.TextField = (value, o) => {
    const h = node("textfield", { text: value, placeholder: o?.placeholder ?? null, autofocus: o?.autofocus ?? true });
    handlers[h.__nodeId] = { submit: o?.onSubmit };
    return h;
  };
  g.ForEach = (o, template) => {
    const h = node("group", {}, read(o.items).map((item) => template(() => item, String(o.key ? o.key(item) : item.id))));
    if (o.onMove) handlers[h.__nodeId] = { move: o.onMove };
    if (o.onDragChange) prop(h.__nodeId, "reportsDrag", true);
    return h;
  };

  g.Reorderable = g.ForEach;

  g.data = new Proxy({}, { get: (_t, key) => () => store[key] });
  g.signal = (initial) => {
    let value = initial;
    return [() => value, (next) => { value = next; render(); }];
  };
  g.computed = (fn) => fn;

  g.cmux = (method, params) => __host_action(JSON.stringify({ kind: "cmux", method, params: params ?? {} }));
  g.openURL = (url) => __host_action(JSON.stringify({ kind: "openURL", url: String(url) }));
  g.log = (message) => __host_action(JSON.stringify({ kind: "log", message: String(message) }));
  g.clipboard = Object.freeze({ write: (text) => __host_clipboardWrite(String(text ?? "")) === true });

  function render() {
    if (!mount) return;
    const root = mount();
    for (const k of Object.keys(opts ?? {})) prop(root.__nodeId, k, opts[k]);
    ops.push({ op: "root", id: root.__nodeId });
    flush();
  }

  g.__setData = (key, json) => { store[key] = JSON.parse(json); render(); };
  g.__dispatch = (id, event, json) => {
    const fn = handlers[id]?.[event];
    if (fn) fn(json ? JSON.parse(json) : null);
    flush();
  };
  g.sidebar = (fn, o) => { mount = fn; opts = o; render(); };
})();
