type Listener = (error: Error) => void

export type JsdomConsole = {
  listeners(event: 'jsdomError'): Listener[]
  removeAllListeners(event: 'jsdomError'): void
  on(event: 'jsdomError', listener: Listener): void
}

const NOISE = 'Not implemented: navigation to another Document'

export function dropNavigationNoise(vc: JsdomConsole) {
  const saved = vc.listeners('jsdomError')
  vc.removeAllListeners('jsdomError')
  vc.on('jsdomError', error => {
    if (error.message !== NOISE) for (const listener of saved) listener(error)
  })
}
