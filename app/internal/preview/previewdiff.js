// The body of `patrol preview diff` for one route; Go calls it with {before, after, route, nonce}.
await (async args => {
  page.setDefaultTimeout(5000)
  page.setDefaultNavigationTimeout(15000)

  // Runs in the page: one line per node, the live parts masked.
  const read = ([top], origin) => {
    const ages = /(?<![\w.#-])\d+(?:s|m|h|d| min)(?![\w-])/g
    const upd = /^(?:New|Installed|Available)(?:: \d+)?$/
    const clean = s => s.split(origin).join('ORIGIN').replace(/:r[0-9a-z]+:|«r[0-9a-z]+»|_[rR]_[0-9a-z]+_/g, 'ID')
    const out = []
    const walk = (el, d, u, w) => {
      const p = ' '.repeat(d)
      const tag = el.tagName.toLowerCase()
      const time = tag === 'time'
      const data = el.hasAttribute('data-live')
      const up = tag === 'button' && upd.test(el.getAttribute('title') || '')
      const verb = el.classList.contains('mechanic-phase-3')
      const at = Array.from(el.attributes)
        .filter(a => a.name !== 'style' && !(data && a.name === 'title'))
        .map(({ name: n, value: v }) => {
          v = clean(v)
          if (time && (n === 'title' || n === 'datetime')) v = 'TIME'
          else if (up && (n === 'title' || n === 'aria-label')) v = v.replace(upd, 'UPDATES')
          else if (verb && n === 'title') v = 'WORD'
          else if (n === 'title') v = v.replace(ages, 'AGE')
          return n + '=' + JSON.stringify(v)
        })
        .sort()
      out.push(p + [tag, ...at].join(' '))
      if (el.getAttribute('data-testid') === 'scene') return
      if (time || data) {
        out.push(p + (time ? ' "TIME"' : ' "LIVE"'))
        return
      }
      u ||= up
      w ||= verb
      // React splits one string into several text nodes.
      let s = ''
      const put = () => {
        let t = clean(s).trim()
        s = ''
        if (!t) return
        if (w) t = 'WORD'
        else if (tag === 'span' && el.classList.contains('tabular-nums') && /^([01]\d|2[0-3]):[0-5]\d:[0-5]\d$/.test(t)) t = 'CLOCK'
        if (u) t = t.replace(/↑\d*/g, '↑N')
        out.push(p + ' ' + JSON.stringify(t.replace(ages, 'AGE')))
      }
      for (const c of el.childNodes) {
        if (c.nodeType === 3) s += c.textContent
        else if (c.nodeType === 1) {
          put()
          if (!/^(SCRIPT|STYLE)$/.test(c.tagName)) walk(c, d + 1, u, w)
        }
      }
      put()
    }
    if (top?.childElementCount) walk(top, 0)
    if (top?.parentNode.dataset.fetching > 0) out.push(' "Loading…"')
    return out.join('\n')
  }

  // The first differing line of two reads, cut around its first differing character.
  const diff = (was, now) => {
    const a = was.split('\n'), b = now.split('\n')
    let i = 0, j = 0
    while (a[i] === b[i]) i++
    const [x, y] = [a[i], b[i]].map(s => (s || '').trim())
    while (x[j] && x[j] === y[j]) j++
    j = j > 20 && j - 20
    return '\n- ' + x.slice(j, j + 70) + '\n+ ' + y.slice(j, j + 70)
  }

  const body = page.locator('body')
  const tree = async base => {
    const url = base + args.route
    await page.goto(url)
    // A picked tab and drafts stay in the origin's storage; a blocked delete ends at about:blank.
    await body.evaluateAll(() => {
      localStorage.clear(), sessionStorage.clear()
      const r = indexedDB.deleteDatabase('patrol-drafts')
      return new Promise(d => (r.onsuccess = r.onerror = r.onblocked = () => d()))
    })
    // A change of the hash alone would keep the document.
    await page.goto('about:blank')
    await page.goto(url)
    let was, now, bad
    for (let i = 0; i < 30; i++) {
      await page.waitForTimeout(400)
      was = now
      now = await body.evaluateAll(read, new URL(base).origin)
      bad = now.match(/^.*(Loading the board…|Waiting for patrol…).*|^ +"Loading…"$/m)
      if (now === was && !bad) return now
    }
    throw new Error('the page did not settle: ' + url + ' ' + (now === was ? bad[0].trim().slice(0, 70) : diff(was, now)))
  }

  const payload = await body.evaluateAll(
    (_, s) => btoa(Array.from(new TextEncoder().encode(s), b => String.fromCharCode(b)).join('')),
    JSON.stringify({ before: await tree(args.before), after: await tree(args.after) }),
  )
  // Joined at run time: an echo of this source holds no whole marker.
  const mark = end => ['<<patrol-diff', args.nonce, end + '>>'].join(':')
  console.log(mark('begin') + payload + mark('end'))
})
