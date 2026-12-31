import React, { useEffect, useImperativeHandle, useRef, useState } from 'react'
import RFB from '@novnc/novnc'

export interface NoVNCViewerHandle {
  sendCtrlAltDel: () => void
  disconnect: () => void
}

interface NoVNCViewerProps {
  wsUrl: string
  viewOnly?: boolean
  onStateChange?: (state: 'connecting' | 'connected' | 'disconnected' | 'error', detail?: string) => void
}

export const NoVNCViewer = React.forwardRef<NoVNCViewerHandle, NoVNCViewerProps>(
  ({ wsUrl, viewOnly = false, onStateChange }, ref) => {
    const containerRef = useRef<HTMLDivElement>(null)
    const rfbRef = useRef<RFB | null>(null)
    const [status, setStatus] = useState<'connecting' | 'connected' | 'disconnected' | 'error'>('connecting')
    const [detail, setDetail] = useState<string>('Opening encrypted WebSocket relay…')

    useImperativeHandle(ref, () => ({
      sendCtrlAltDel: () => rfbRef.current?.sendCtrlAltDel(),
      disconnect: () => rfbRef.current?.disconnect(),
    }))

    useEffect(() => {
      if (!containerRef.current || !wsUrl) return
      let disposed = false
      setStatus('connecting')
      setDetail('Negotiating RFB framebuffer over tenant-isolated relay…')
      onStateChange?.('connecting')

      const rfb = new RFB(containerRef.current, wsUrl, {
        wsProtocols: ['binary'],
        shared: true,
      })
      rfb.scaleViewport = true
      rfb.resizeSession = false
      rfb.viewOnly = viewOnly
      rfb.showDotCursor = true
      rfbRef.current = rfb

      const onConnect = () => {
        if (disposed) return
        setStatus('connected')
        setDetail('')
        onStateChange?.('connected')
        rfb.focus()
      }
      const onDisconnect = (evt: CustomEvent) => {
        if (disposed) return
        const clean = Boolean((evt.detail as { clean?: boolean })?.clean)
        const next = clean ? 'disconnected' : 'error'
        const msg = clean ? 'Console disconnected.' : 'Connection closed unexpectedly.'
        setStatus(next)
        setDetail(msg)
        onStateChange?.(next, msg)
      }
      const onSecurityFailure = (evt: CustomEvent) => {
        if (disposed) return
        const reason = String((evt.detail as { reason?: string })?.reason || 'Authentication failed')
        setStatus('error')
        setDetail(`VNC security failure: ${reason}`)
        onStateChange?.('error', reason)
      }

      rfb.addEventListener('connect', onConnect)
      rfb.addEventListener('disconnect', onDisconnect)
      rfb.addEventListener('securityfailure', onSecurityFailure)

      return () => {
        disposed = true
        rfb.removeEventListener('connect', onConnect)
        rfb.removeEventListener('disconnect', onDisconnect)
        rfb.removeEventListener('securityfailure', onSecurityFailure)
        try {
          rfb.disconnect()
        } catch {
          // ignore disconnect cleanup error
        }
        rfbRef.current = null
      }
    }, [wsUrl, viewOnly])

    return (
      <div style={{ position: 'relative', width: '100%', height: 520, background: '#000', border: '1px solid var(--border-subtle)', borderRadius: 2, overflow: 'hidden' }}>
        <div ref={containerRef} style={{ width: '100%', height: '100%' }} />
        {status !== 'connected' && (
          <div
            className="mono"
            style={{
              position: 'absolute',
              inset: 0,
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              background: 'rgba(0,0,0,0.75)',
              color: status === 'error' ? '#f87171' : '#93c5fd',
              fontSize: 12,
              padding: 16,
              textAlign: 'center',
              pointerEvents: 'none',
            }}
          >
            {detail || (status === 'connecting' ? 'Connecting…' : 'Disconnected')}
          </div>
        )}
      </div>
    )
  }
)

NoVNCViewer.displayName = 'NoVNCViewer'
