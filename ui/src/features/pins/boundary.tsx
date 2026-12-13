import { Component, type ErrorInfo, type ReactNode } from 'react'

import { reportOnce } from '../../sdk'

// A pin that throws while drawing leaves the block; the rest of the page stays.
export class PinBoundary extends Component<{ id: number; children: ReactNode }, { failed: boolean }> {
  state = { failed: false }

  static getDerivedStateFromError() {
    return { failed: true }
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    reportOnce(`pin:${this.props.id}: ${error.message}`, [error.stack, info.componentStack].filter(Boolean).join('\n'))
  }

  render() {
    return this.state.failed ? null : this.props.children
  }
}
