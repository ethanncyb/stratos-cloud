import React from 'react'

interface State {
  hasError: boolean
  message: string
}

export class ErrorBoundary extends React.Component<{ children: React.ReactNode }, State> {
  state: State = { hasError: false, message: '' }

  static getDerivedStateFromError(error: Error): State {
    return { hasError: true, message: error?.message || 'Unexpected rendering error' }
  }

  componentDidCatch(error: Error, info: React.ErrorInfo) {
    console.error('UI ErrorBoundary caught:', error, info.componentStack)
  }

  render() {
    if (this.state.hasError) {
      return (
        <div
          style={{
            minHeight: '100vh',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            background: 'var(--bg-void)',
            color: 'var(--text-primary)',
            padding: 24,
          }}
        >
          <div className="panel" style={{ maxWidth: 460, width: '100%', padding: 28 }}>
            <div className="eyebrow" style={{ color: 'var(--status-abort-fg)' }}>
              CONSOLE RECOVERY
            </div>
            <h1 style={{ fontFamily: 'var(--font-display)', fontSize: 22, margin: '8px 0' }}>
              Something went wrong
            </h1>
            <p style={{ color: 'var(--text-secondary)', fontSize: 13, margin: '0 0 18px' }}>
              {this.state.message}
            </p>
            <button
              className="btn btn-primary"
              onClick={() => window.location.reload()}
            >
              Reload Console
            </button>
          </div>
        </div>
      )
    }
    return this.props.children
  }
}
