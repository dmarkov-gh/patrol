// Installs patrolLayoutBoxes of `patrol preview diff --layout`: runs in the page after patrolLayout's title pass.
(() => {
  globalThis.patrolLayoutBoxes = () => {
    const { list, css, box, shown, add, still } = window.patrolTools
    const all = s => document.querySelectorAll(s)

    for (const el of all('button,summary,select,input,textarea,a[href],[role=button],[role=tab],[role=menuitem],[role=switch]')) {
      const b = box(el), s = css(el)
      if (!shown(el, b) || el.closest('[aria-hidden=true],.md') || (el.tagName === 'A' && s.display === 'inline')) continue
      let { left, top, right, bottom } = b
      const grow = (x, y, w, h) => {
        // An `auto` offset reads as NaN.
        if (isNaN(x + y + w + h)) return
        left = Math.min(left, x)
        top = Math.min(top, y)
        right = Math.max(right, x + w)
        bottom = Math.max(bottom, y + h)
      }
      const host = s.position === 'static' ? el.offsetParent : el
      for (const part of ['::before', '::after']) {
        const a = css(el, part)
        if (a.content === 'none' || a.position !== 'absolute' || !host) continue
        const [x, y, w, h] = [a.left, a.top, a.width, a.height].map(parseFloat)
        grow(box(host).left + x, box(host).top + y, w, h)
      }
      const label = el.closest('label')
      if (label) grow(box(label).left, box(label).top, box(label).width, box(label).height)
      const w = right - left, h = bottom - top
      // 44 is the largest target a rule asks for.
      if (Math.min(w, h) < 44) add('target', el, { w, h, still: !!el.closest(still) })

      let p = el.parentElement
      const row = p.closest('li,tr,[role=row],[data-record-row]')
      // A box that scrolls or clips between the two hides what lies outside it.
      while (row && p !== row && css(p).overflow === 'visible') p = p.parentElement
      if (!row || p !== row || !box(row).width) continue
      const r = box(row)
      const over = Math.max(r.left - b.left, r.top - b.top, b.right - r.right, b.bottom - r.bottom)
      if (over > 0) add('row', el, { over })
    }

    for (const el of all('body *')) {
      const x = el.scrollWidth - el.clientWidth, y = el.scrollHeight - el.clientHeight
      if (x < 2 && y < 2) continue
      const s = css(el), b = box(el)
      // main scrolls the page.
      if (!/auto|scroll/.test(s.overflow) || el.matches('main,pre,textarea,.md *') || !shown(el, b)) continue
      const mask = (s.maskImage || '').replace(/\s/g, '')
      const first = /^linear-gradient\((to\w+,)?(rgba\(0,0,0,0\)|transparent)/.test(mask)
      const last = /(rgba\(0,0,0,0\)|transparent)(\d+%)?\)$/.test(mask)
      const fades = [...el.parentElement.querySelectorAll('[aria-hidden]')]
        .filter(f => css(f).backgroundImage.includes('gradient'))
        .map(box)
      const edges = [
        ['top', el.scrollTop, first],
        ['bottom', y - el.scrollTop, last],
        ['left', el.scrollLeft, first],
        ['right', x - el.scrollLeft, last],
      ]
        .filter(([side, hidden, masked]) => hidden > 1 && !masked && !fades.some(f => Math.abs(f[side] - b[side]) < 4))
        .map(([side]) => side)
      if (edges.length) add('fade', el, { edges })
    }
    return list
  }
})
