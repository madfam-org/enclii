import { ImageResponse } from 'next/og'

export const size = { width: 32, height: 32 }
export const contentType = 'image/png'

/** A lit green lamp on the night ground: one filled cell (see DESIGN.md). */
export default function Icon() {
  return new ImageResponse(
    (
      <div
        style={{
          width: 32,
          height: 32,
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          background: '#0b0e13',
        }}
      >
        <div style={{ width: 18, height: 18, background: '#00ff9d' }} />
      </div>
    ),
    { ...size }
  )
}
