// Installs patrolLayoutLines of `patrol preview diff --layout`: adds the `separator` measures to patrolLayout's list.
(() => {
  globalThis.patrolLayoutLines = () => {
    const { css, box, add, still } = window.patrolTools
    const drawn = (s, side) => {
      const colour = s['border' + side + 'Color'].replace(/\s/g, '')
      return parseFloat(s['border' + side + 'Width']) > 0 && s['border' + side + 'Style'] !== 'none'
        && !/^transparent$|^rgba\(.*,0\)$|\/0%?\)$/.test(colour)
    }
    // Whether an ancestor cuts the line off. A scroller cuts nothing: `view` is the nearest one, `off` says the line is
    // scrolled out of one.
    const clipped = (el, l) => {
      let sx, sy
      for (let p = el.parentElement; p && p !== document.body; p = p.parentElement) {
        const { overflowX: x, overflowY: y } = css(p)
        const r = box(p)
        const outX = l.right <= r.left || l.left >= r.right
        const outY = l.bottom <= r.top || l.top >= r.bottom
        if (!sx && outX && /hidden|clip/.test(x) || !sy && outY && /hidden|clip/.test(y)) return true
        const ax = /auto|scroll/.test(x), ay = /auto|scroll/.test(y)
        sx ||= ax
        sy ||= ay
        if (ax || ay) l.view ||= p
        if (ax && outX || ay && outY) l.off = true
      }
    }

    const lines = []
    for (const el of document.querySelectorAll('body *')) {
      const s = css(el)
      const sides = ['Top', 'Bottom'].filter(side => drawn(s, side))
      if (!sides.length || el.closest('.md,[aria-hidden=true],' + still)) continue
      const b = box(el)
      // A 1px divider has no height to speak of.
      if (b.width <= 1 || !el.checkVisibility({ visibilityProperty: true, opacityProperty: true })) continue
      const framed = drawn(s, 'Left') && drawn(s, 'Right')
      for (const side of sides) {
        const width = parseFloat(s['border' + side + 'Width'])
        const top = side === 'Top' ? b.top : b.bottom - width
        const l = { el, framed, top, bottom: top + width, left: b.left, right: b.right }
        if (!clipped(el, l)) lines.push(l)
      }
    }
    lines.sort((x, y) => x.top - y.top)

    lines.forEach((up, i) => {
      for (let j = i + 1; j < lines.length; j++) {
        const low = lines[j]
        const gap = low.top - up.bottom
        if (gap > 2) break
        // Lines that coincide are drawn as one.
        if (gap < -0.5 || low.el === up.el || (low.framed && up.framed)) continue
        if (Math.min(low.right, up.right) - Math.max(low.left, up.left) <= 1) continue
        // Where a scrolled-out line would be drawn, the screen shows something else.
        if ((low.off || up.off) && low.view !== up.view) continue
        const id = up.el.closest('[id]')?.id
        // Most share the page's id: the text or classes tell which line it is.
        const text = (low.el.textContent.trim() || low.el.getAttribute('class') || '').slice(0, 40)
        add('separator', low.el, { with: (id ? '#' + id + ' ' : '') + up.el.tagName.toLowerCase(), gap, text })
      }
    })
  }
})
