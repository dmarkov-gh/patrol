// The body of `patrol preview diff` for one route; Go calls it with {before, after, route, nonce, layout}.
await (async args => {
  page.setDefaultTimeout(5e3)
  page.setDefaultNavigationTimeout(15e3)

  // Runs in the page: one line per node, the live parts masked.
  const read = ([top], src) => {
    const age = /(?<![\w.#-])\d+(?:s|m|h|d| min)(?![\w-])/g,
      upd = /^(?:New|Installed|Available)(?:: \d+)?$/,
      clean = s => s.replaceAll(src, 'ORIGIN').replace(/:r[0-9a-z]+:|«r[0-9a-z]+»|_[rR]_[0-9a-z]+_/g, 'ID'),
      out = []
    const walk = (el, d, u, w) => {
      const p = ' '.repeat(d),
        tag = el.tagName.toLowerCase(),
        time = tag === 'time',
        data = 'live' in el.dataset,
        up = tag === 'button' && upd.test(el.title),
        vb = el.matches('.mechanic-phase-3'),
        at = [...el.attributes]
        // A key cue sets data-left only once a frame has drawn it.
        .filter(a => !/style|data-left/.test(a.name) && !(data && a.name === 'title'))
        .map(({ name: n, value: v }) => {
          v = clean(v)
          if (time && (n === 'title' || n === 'datetime')) v = 'TIME'
          else if (up && (n === 'title' || n === 'aria-label')) v = v.replace(upd, 'UPDATES')
          else if (vb && n === 'title') v = 'WORD'
          else if (n === 'title') v = v.replace(age, 'AGE')
          return n + '=' + JSON.stringify(v)
        })
        .sort()
      out.push(p + [tag, ...at].join(' '))
      if (el.dataset.testid === 'scene') return
      if (time || data) {
        out.push(p + (time ? ' "TIME"' : ' "LIVE"'))
        return
      }
      u ||= up
      w ||= vb
      // React splits one string into several text nodes.
      let s = ''
      const put = () => {
        let t = clean(s).trim()
        s = ''
        if (!t) return
        if (w) t = 'WORD'
        else if (el.matches('span.tabular-nums') && /^([01]\d|2[0-3]):[0-5]\d:[0-5]\d$/.test(t)) t = 'CLOCK'
        if (u) t = t.replace(/↑\d*/g, '↑N')
        out.push(p + ' ' + JSON.stringify(t.replace(age, 'AGE')))
      }
      for (const c of el.childNodes) {
        if (c.nodeType === 3) s += c.textContent
        else if (c.nodeType === 1) {
          put()
          if (!c.matches('script,style')) walk(c, d + 1, u, w)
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

  const body = page.locator('body'),
    layout = []
  // What the script waits for; giving up drops p, so the abandoned work cannot move the page.
  let p = page, at, t
  const go = u => ((at = 'page load ' + u), p.goto(u))
  const tree = async base => {
    const url = base + args.route
    await go(url)
    // A picked tab and drafts stay in the origin's storage. A pending deleteDatabase hangs later opens of the origin,
    // and evaluate has no timeout: clear the store and give a silent IndexedDB 2s.
    at = 'storage reset ' + url
    await body.evaluateAll(() => {
      localStorage.clear(), sessionStorage.clear()
      const f = 'files', r = indexedDB.open('patrol-drafts', 1)
      r.onupgradeneeded = () => r.result.createObjectStore(f)
      return new Promise(d => {
        setTimeout(d, 2e3)
        r.onsuccess = () => {
          const b = r.result, x = b.transaction(f, 'readwrite')
          x.objectStore(f).clear()
          x.oncomplete = () => d(b.close())
        }
      })
    })
    // A change of the hash alone would keep the document.
    await go('about:blank')
    await go(url)
    at = 'data request ' + url
    let was, now, bad
    for (let i = 0; i < 30; i++) {
      await p.waitForTimeout(400)
      was = now
      now = await body.evaluateAll(read, new URL(base).origin)
      bad = now.match(/^.*(Loading the board…|Waiting for patrol…).*|^ +"Loading…"$/m)
      if (now === was && !bad) {
        layout.push(args.layout && (await globalThis.patrolLayout?.(p)))
        return now
      }
    }
    throw Error('the page did not settle: ' + url + ' ' + (now === was ? bad[0].trim().slice(0, 70) : diff(was, now)))
  }

  const late = new Promise((_, no) => (t = setTimeout(() => no(Error('gave up on ' + at, (p = 0))), 5e4)))
  const json = await Promise.race([
    late,
    (async () => JSON.stringify({ before: await tree(args.before), after: await tree(args.after), layout }))(),
  ]).finally(() => clearTimeout(t))

  // Joined at run time: an echo of this source holds no whole marker.
  const mark = end => '<<patrol-diff:' + args.nonce + ':' + end + '>>'
  console.log(
    mark('begin') +
      (await body.evaluateAll(
        (_, s) => btoa(Array.from(new TextEncoder().encode(s), b => String.fromCharCode(b)).join('')),
        json,
      )) +
      mark('end'),
  )
})
