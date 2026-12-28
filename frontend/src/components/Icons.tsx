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
      <rect x="4" y="6" width="24" height="20" rx="2" stroke="currentColor" strokeWidth="1.9" />
      <path d="M9 13H23M9 19H18" stroke="currentColor" strokeWidth="1.9" strokeLinecap="square" />
      <circle cx="22.5" cy="19" r="1.8" fill="#38bdf8" />
    </svg>
  )
}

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
