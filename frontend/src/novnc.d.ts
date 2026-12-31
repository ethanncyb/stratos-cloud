declare module '@novnc/novnc' {
  export default class RFB {
    constructor(
      target: HTMLElement,
      url: string | WebSocket,
      options?: {
        shared?: boolean
        repeaterID?: string
        wsProtocols?: string[]
        credentials?: { password?: string; username?: string; target?: string }
      }
    )
    scaleViewport: boolean
    resizeSession: boolean
    clipViewport: boolean
    viewOnly: boolean
    showDotCursor: boolean
    addEventListener(type: string, listener: (evt: CustomEvent) => void): void
    removeEventListener(type: string, listener: (evt: CustomEvent) => void): void
    sendCtrlAltDel(): void
    sendKey(keysym: number, code: string | null, down?: boolean): void
    disconnect(): void
    focus(): void
  }
}
