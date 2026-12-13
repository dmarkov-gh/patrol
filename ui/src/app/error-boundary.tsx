import { Copy, RotateCw } from 'lucide-react'
import { Component, type ErrorInfo, type ReactNode } from 'react'

import { reportOnce } from '../lib/page-errors'
import { OWN_UI } from '../lib/store'
import { Broken, btn } from './broken'

type Props = { children: ReactNode; resetKey?: string }
type State = { resetKey?: string; error: Error | null; stack: string; copy: 'idle' | 'done' | 'failed' }

const COPY_LABEL = { idle: 'Copy error', done: 'Copied', failed: 'Copy failed' }

export class ErrorBoundary extends Component<Props, State> {
  state: State = { error: null, stack: '', copy: 'idle' }

  // Not componentDidUpdate: that would clear the error of a page that throws on the navigating render.
  static getDerivedStateFromProps({ resetKey }: Props, state: State): Partial<State> | null {
    return resetKey === state.resetKey ? null : { resetKey, error: null, stack: '', copy: 'idle' }
  }

  static getDerivedStateFromError(error: Error): Partial<State> {
    return { error }
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error(error, info.componentStack)
    reportOnce(error.message, [error.stack, info.componentStack].filter(Boolean).join('\n'))
    this.setState({ stack: info.componentStack ?? '' })
  }

  copy = async () => {
    const { error, stack } = this.state
    if (!error) return
    const text = [error.message, error.stack, stack, `url: ${location.href}`, `build: ${OWN_UI ?? 'dev'}`].join('\n')
    try {
      await navigator.clipboard.writeText(text)
      this.setState({ copy: 'done' })
    } catch {
      this.setState({ copy: 'failed' })
    }
  }

  render() {
    const { error, copy } = this.state
    if (!error) return this.props.children
    return (
      <Broken title="The page broke" text={error.message}>
        <button type="button" className={btn} onClick={() => void this.copy()}>
          <Copy className="size-3.5" />
          {COPY_LABEL[copy]}
        </button>
        <button type="button" className={btn} onClick={() => location.reload()}>
          <RotateCw className="size-3.5" />
          Reload
        </button>
      </Broken>
    )
  }
}
