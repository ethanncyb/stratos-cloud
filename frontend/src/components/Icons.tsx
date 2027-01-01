import React from 'react'

export const BrandLogo: React.FC<{ logoUrl?: string; size?: number }> = ({ logoUrl, size = 24 }) => {
  if (logoUrl) {
    return (
      <img
        src={logoUrl}
        alt="Platform logo"
        style={{
          width: size,
          height: size,
          objectFit: 'contain',
          borderRadius: 2,
          display: 'block',
        }}
      />
    )
  }
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 32 32"
      fill="none"
      xmlns="http://www.w3.org/2000/svg"
      aria-hidden="true"
    >
      <path
        d="M16 11.2C14.1 15.6 10.6 18.8 6 20.1V22.9C10.5 21.8 13.9 19.3 16 15.6C18.1 19.3 21.5 21.8 26 22.9V20.1C21.4 18.8 17.9 15.6 16 11.2Z"
        fill="currentColor"
      />
      <path
        d="M16 18.1C14.1 21.4 10.6 23.6 6 24.4V26.6C10.5 25.9 14.0 24.1 16 21.2C18.0 24.1 21.5 25.9 26 26.6V24.4C21.4 23.6 17.9 21.4 16 18.1Z"
        fill="currentColor"
        fillOpacity="0.88"
      />
      <circle cx="16" cy="7.5" r="2.2" fill="#38bdf8" />
    </svg>
  )
}

export const CopilotMark: React.FC<{ size?: number }> = ({ size = 16 }) => (
  <svg
    width={size}
    height={size}
    viewBox="0 0 24 24"
    fill="none"
    xmlns="http://www.w3.org/2000/svg"
    aria-hidden="true"
  >
    <circle cx="12" cy="12" r="8.5" stroke="currentColor" strokeWidth="1.4" strokeOpacity="0.45" />
    <ellipse cx="12" cy="12" rx="10" ry="4.2" transform="rotate(-28 12 12)" stroke="currentColor" strokeWidth="1.5" />
    <circle cx="12" cy="12" r="2.6" fill="#38bdf8" />
    <circle cx="19.8" cy="7.9" r="1.3" fill="currentColor" />
  </svg>
)

export const StatusBadge: React.FC<{ status: string; label?: string }> = ({ status, label }) => {
  const norm = status.toLowerCase()
  const showDot = ['running', 'online', 'stopped', 'suspended', 'maintenance'].includes(norm)
  return (
    <span className={`badge badge-${norm}`}>
      {showDot && <span className="badge-dot" />}
      {label || status}
    </span>
  )
}
