import React, { useEffect, useRef, useState } from 'react'
import {
  Send,
  X,
  ShieldAlert,
  CheckCircle2,
  XCircle,
  Sparkles,
  Wrench,
  RotateCcw,
} from 'lucide-react'
import { api } from '../api'
import type { ChatStatus, ChatToolResult, PendingChatAction } from '../types'
import { CopilotMark } from './Icons'

interface ChatMessage {
  id: string
  role: 'user' | 'assistant'
  text: string
  actions?: ChatToolResult[]
  pending?: PendingChatAction | null
  source?: string
  timestamp: string
}

interface ChatBotPanelProps {
  open: boolean
  activeTenantId: string
  activeTenantName: string
  activePool: string
  onClose: () => void
  onActionExecuted: () => Promise<void>
}

// Safe inline markdown renderer (bold **text** and inline code `code`) without dangerouslySetInnerHTML.
function renderInline(line: string): React.ReactNode[] {
  const parts: React.ReactNode[] = []
  const re = /(\*\*[^*]+\*\*|`[^`]+`)/g
  let last = 0
  let match: RegExpExecArray | null
  let key = 0
  while ((match = re.exec(line)) !== null) {
    if (match.index > last) {
      parts.push(line.slice(last, match.index))
    }
    const tok = match[0]
    if (tok.startsWith('**') && tok.endsWith('**')) {
      const inner = tok.slice(2, -2)
      parts.push(
        <strong key={key++} style={{ color: 'var(--text-heading)', fontWeight: 600 }}>
          {inner.includes('`') ? renderInline(inner) : inner}
        </strong>
      )
    } else if (tok.startsWith('`') && tok.endsWith('`')) {
      parts.push(
        <code key={key++} className="chat-code">
          {tok.slice(1, -1)}
        </code>
      )
    }
    last = re.lastIndex
  }
  if (last < line.length) parts.push(line.slice(last))
  return parts
}

function renderRichText(text: string): React.ReactNode {
  const lines = String(text ?? '').split('\n')
  return lines.map((line, i) => {
    const trimmed = line.trim()
    if (!trimmed) return <div key={i} style={{ height: 6 }} />
    if (trimmed.startsWith('- ')) {
      return (
        <div key={i} className="chat-bullet">
          <span className="chat-bullet-dot">•</span>
          <span>{renderInline(trimmed.slice(2))}</span>
        </div>
      )
    }
    return (
      <div key={i} style={{ lineHeight: 1.5 }}>
        {renderInline(line)}
      </div>
    )
  })
}

export const ChatBotPanel: React.FC<ChatBotPanelProps> = ({
  open,
  activeTenantId,
  activeTenantName,
  activePool,
  onClose,
  onActionExecuted,
}) => {
  const [status, setStatus] = useState<ChatStatus | null>(null)
  const [messages, setMessages] = useState<ChatMessage[]>([
    {
      id: 'welcome',
      role: 'assistant',
      text:
        '**Stratos Copilot** is ready — powered by **`ethanncyb/proxmox-mcp-server`** (374 Proxmox MCP tools).\n' +
        'All commands are strictly scoped to your active project pool and role permissions.\n\n' +
        'Try: `List my VMs`, `Check cluster status`, `Snapshot <vm> as pre-upgrade`, or `List MCP tools`.',
      timestamp: new Date().toISOString(),
    },
  ])
  const [input, setInput] = useState('')
  const [busy, setBusy] = useState(false)
  const endRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!open) return
    api
      .chatStatus(activeTenantId)
      .then(setStatus)
      .catch(() => {})
  }, [open, activeTenantId])

  useEffect(() => {
    endRef.current?.scrollIntoView({ behavior: 'smooth' })
  }, [messages, busy])

  if (!open) return null

  const sendMessage = async (text: string) => {
    const trimmed = text.trim()
    if (!trimmed || busy) return
    setInput('')
    const userMsg: ChatMessage = {
      id: `u-${Date.now()}`,
      role: 'user',
      text: trimmed,
      timestamp: new Date().toISOString(),
    }
    setMessages((prev) => [...prev, userMsg])
    setBusy(true)
    try {
      const res = await api.chat({ message: trimmed }, activeTenantId)
      setMessages((prev) => [
        ...prev,
        {
          id: `a-${Date.now()}`,
          role: 'assistant',
          text: res.reply,
          actions: res.actions,
          pending: res.pendingConfirmation || null,
          source: res.mode,
          timestamp: res.timestamp,
        },
      ])
      if (res.actions?.some((a) => a.status === 'ok' && !['list_vms', 'get_vm_status', 'list_vm_snapshots', 'get_cluster_status', 'list_storage', 'get_pool', 'list_cluster_tasks', 'tools/list'].includes(a.tool))) {
        await onActionExecuted()
      }
    } catch (e) {
      setMessages((prev) => [
        ...prev,
        {
          id: `err-${Date.now()}`,
          role: 'assistant',
          text: `Error: ${e instanceof Error ? e.message : 'Request failed'}`,
          timestamp: new Date().toISOString(),
        },
      ])
    } finally {
      setBusy(false)
    }
  }

  const handleConfirm = async (msgId: string, action: PendingChatAction) => {
    if (busy) return
    setBusy(true)
    try {
      const res = await api.chat({ confirmActionId: action.id }, activeTenantId)
      setMessages((prev) => [
        ...prev.map((m) => (m.id === msgId ? { ...m, pending: null } : m)),
        {
          id: `c-${Date.now()}`,
          role: 'assistant',
          text: res.reply,
          actions: res.actions,
          source: res.mode,
          timestamp: res.timestamp,
        },
      ])
      await onActionExecuted()
    } catch (e) {
      setMessages((prev) => [
        ...prev.map((m) => (m.id === msgId ? { ...m, pending: null } : m)),
        {
          id: `ce-${Date.now()}`,
          role: 'assistant',
          text: `Confirmation failed: ${e instanceof Error ? e.message : 'Unknown error'}`,
          timestamp: new Date().toISOString(),
        },
      ])
    } finally {
      setBusy(false)
    }
  }

  const handleCancel = async (msgId: string, action: PendingChatAction) => {
    if (busy) return
    setBusy(true)
    try {
      const res = await api.chat({ cancelActionId: action.id }, activeTenantId)
      setMessages((prev) => [
        ...prev.map((m) => (m.id === msgId ? { ...m, pending: null } : m)),
        {
          id: `x-${Date.now()}`,
          role: 'assistant',
          text: res.reply,
          timestamp: res.timestamp,
        },
      ])
    } finally {
      setBusy(false)
    }
  }

  const suggestions = status?.suggestions || [
    'List my VMs',
    'Check cluster status',
    'Check quota usage',
    'List MCP tools',
  ]

  return (
    <div className="overlay-backdrop" onClick={onClose}>
      <aside className="drawer chat-drawer" onClick={(e) => e.stopPropagation()} aria-label="Stratos Copilot MCP Chat">
        <div className="panel-header" style={{ padding: '12px 14px', gap: 10 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 9, minWidth: 0 }}>
            <div className="chat-avatar">
              <CopilotMark size={18} />
            </div>
            <div style={{ minWidth: 0 }}>
              <div className="panel-title" style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                <span>Stratos Copilot</span>
                <span
                  className="tag"
                  style={{
                    color: status?.mcpConnected ? 'var(--status-nominal-fg)' : 'var(--accent-ice)',
                    fontSize: 9,
                  }}
                >
                  {status?.mcpConnected ? 'MCP LIVE' : 'MCP BRIDGE'}
                </span>
              </div>
              <div className="mono" style={{ fontSize: 10, color: 'var(--text-muted)', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                {activeTenantName} ({activePool}) · role: {(status?.effectiveRole || 'read').toUpperCase()}
              </div>
            </div>
          </div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 4 }}>
            <button
              className="btn btn-ghost btn-icon"
              title="Reset conversation"
              onClick={() =>
                setMessages([
                  {
                    id: `welcome-${Date.now()}`,
                    role: 'assistant',
                    text: `Conversation cleared. Active project: **${activeTenantName}** (\`${activePool}\`).`,
                    timestamp: new Date().toISOString(),
                  },
                ])
              }
            >
              <RotateCcw size={13} />
            </button>
            <button id="btn-close-copilot" className="btn btn-ghost btn-icon" title="Close Copilot" onClick={onClose}>
              <X size={15} />
            </button>
          </div>
        </div>

        <div className="chat-meta-bar">
          <Sparkles size={11} />
          <span>
            Sub-repo: <code>ethanncyb/proxmox-mcp-server</code> v{status?.mcpVersion || '3.1.3'} ({status?.mcpTotalTools || 374} tools) ·{' '}
            {status?.assistantMode === 'llm' ? `LLM (${status.llmModel})` : 'Built-in NLP Router'}
          </span>
        </div>

        <div className="chat-messages">
          {messages.map((m) => (
            <div key={m.id} className={`chat-msg chat-msg-${m.role}`}>
              <div className="chat-bubble">
                {renderRichText(m.text)}

                {m.actions && m.actions.length > 0 && (
                  <div className="chat-tools">
                    {m.actions.map((a, idx) => (
                      <div key={idx} className={`chat-tool-pill chat-tool-${a.status}`}>
                        {a.status === 'ok' && <CheckCircle2 size={11} />}
                        {a.status === 'denied' && <ShieldAlert size={11} />}
                        {a.status === 'error' && <XCircle size={11} />}
                        {a.status === 'confirmation_required' && <Wrench size={11} />}
                        <span className="mono">{a.tool}</span>
                        <span style={{ opacity: 0.72 }}>· {a.summary}</span>
                        <span className="mono" style={{ marginLeft: 'auto', opacity: 0.65, fontSize: 9.5 }}>
                          {a.durationMs}ms
                        </span>
                      </div>
                    ))}
                  </div>
                )}

                {m.pending && (
                  <div className="chat-confirm-card">
                    <div className="chat-confirm-title">
                      <ShieldAlert size={13} /> Confirmation Required
                    </div>
                    <div style={{ fontSize: 12, color: 'var(--text-primary)', margin: '6px 0 10px' }}>
                      {renderRichText(m.pending.description)}
                    </div>
                    <div style={{ display: 'flex', gap: 8 }}>
                      <button
                        id="btn-chat-confirm"
                        className="btn btn-danger btn-sm"
                        disabled={busy}
                        onClick={() => handleConfirm(m.id, m.pending!)}
                      >
                        Confirm {m.pending.tool}
                      </button>
                      <button
                        id="btn-chat-cancel"
                        className="btn btn-sm"
                        disabled={busy}
                        onClick={() => handleCancel(m.id, m.pending!)}
                      >
                        Cancel
                      </button>
                    </div>
                  </div>
                )}
              </div>
            </div>
          ))}

          {busy && (
            <div className="chat-msg chat-msg-assistant">
              <div className="chat-bubble mono" style={{ fontSize: 11, color: 'var(--text-muted)' }}>
                Dispatching via MCP bridge…
              </div>
            </div>
          )}
          <div ref={endRef} />
        </div>

        <div className="chat-suggestions">
          {suggestions.map((s) => (
            <button key={s} type="button" className="chat-chip" disabled={busy} onClick={() => sendMessage(s)}>
              {s}
            </button>
          ))}
        </div>

        <form
          className="chat-input-bar"
          onSubmit={(e) => {
            e.preventDefault()
            sendMessage(input)
          }}
        >
          <input
            id="chat-copilot-input"
            className="input"
            placeholder="Ask Copilot (e.g. List my VMs, Reboot vm-101, Snapshot ...)"
            value={input}
            onChange={(e) => setInput(e.target.value)}
            disabled={busy}
            autoFocus
          />
          <button id="btn-chat-send" type="submit" className="btn btn-primary" disabled={busy || !input.trim()}>
            <Send size={13} /> Send
          </button>
        </form>
      </aside>
    </div>
  )
}
