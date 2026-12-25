const LINE = 20
const WIDTH = 1000
const CELL = 100
const STOPS =
  'a[href], button, input, textarea, select, summary, [data-record-row], [data-hero-stop], [data-list-row], [data-desk-row], [role="option"]'

type Box = { left: number; right: number; top: number; bottom: number }

const union = (boxes: Box[]): Box => ({
  left: Math.min(...boxes.map(b => b.left)),
  right: Math.max(...boxes.map(b => b.right)),
  top: Math.min(...boxes.map(b => b.top)),
  bottom: Math.max(...boxes.map(b => b.bottom)),
})

function linesOf(): Map<Element, Box> {
  const boxes = new Map<Element, Box>()
  const inside = new Map<Element, number>()
  let line = 0
  for (const el of document.querySelectorAll(STOPS)) {
    let outer: Element | undefined
    for (let up = el.parentElement?.closest(STOPS); up; up = up.parentElement?.closest(STOPS)) outer = up
    const at = outer && boxes.get(outer)
    if (!outer || !at) {
      boxes.set(el, { left: 0, right: WIDTH, top: line * LINE, bottom: (line + 1) * LINE })
      line++
      continue
    }
    const n = (inside.get(outer) ?? 0) + 1
    inside.set(outer, n)
    boxes.set(el, { left: n * CELL, right: n * CELL + CELL / 2, top: at.top, bottom: at.bottom })
  }
  return boxes
}

// A thin line over the next control in the document's order, or one under the last.
function between(el: Element, lines: Map<Element, Box>): Box {
  let end = 0
  for (const [stop, at] of lines) {
    if (el.compareDocumentPosition(stop) & Node.DOCUMENT_POSITION_FOLLOWING)
      return { left: 0, right: WIDTH, top: at.top - 2, bottom: at.top }
    end = at.bottom
  }
  return { left: 0, right: WIDTH, top: end, bottom: end + LINE }
}

// Gives jsdom a layout for the arrows until the result runs: each control or row on a line of its own in the document's
// order, those inside it side by side on its line, any other element around what it holds.
export function stubLayout(): () => void {
  const real = Reflect.get(Element.prototype, 'getBoundingClientRect')
  const all = document.getElementsByTagName('*')
  let lines: Map<Element, Box> | undefined
  let size = 0
  Element.prototype.getBoundingClientRect = function (this: Element) {
    if (!lines || size !== all.length) {
      lines = linesOf()
      size = all.length
      queueMicrotask(() => (lines = undefined))
    }
    const held = lines
    const own = held.get(this)
    const inner = own ? [own] : [...held].flatMap(([el, at]) => (this.contains(el) ? [at] : []))
    const at = inner.length ? union(inner) : between(this, held)
    return new DOMRect(at.left, at.top, at.right - at.left, at.bottom - at.top)
  }
  return () => void Reflect.set(Element.prototype, 'getBoundingClientRect', real)
}
