const GUARD_KEY = 'preload:reloaded'
const GUARD_MS = 10000

type Target = {
  addEventListener(type: string, listener: (e: Event) => void): void
  sessionStorage: Pick<Storage, 'getItem' | 'setItem'>
  location: Pick<Location, 'reload'>
}

// installPreloadReload reloads the page when a lazy chunk fails to load (a new build replaced its hashed file), once per
// guard window; a failure inside the window goes through.
export function installPreloadReload(win: Target = window, now: () => number = Date.now): void {
  win.addEventListener('vite:preloadError', e => {
    const last = Number(win.sessionStorage.getItem(GUARD_KEY) ?? 0)
    if (now() - last < GUARD_MS) return
    win.sessionStorage.setItem(GUARD_KEY, String(now()))
    e.preventDefault()
    win.location.reload()
  })
}
