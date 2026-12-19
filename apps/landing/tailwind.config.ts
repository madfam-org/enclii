import type { Config } from 'tailwindcss'

const monospace = ['var(--font-mono)']

const config: Config = {
  content: [
    './src/pages/**/*.{js,ts,jsx,tsx,mdx}',
    './src/components/**/*.{js,ts,jsx,tsx,mdx}',
    './src/app/**/*.{js,ts,jsx,tsx,mdx}',
  ],
  theme: {
    extend: {
      // One monospace family, flat, and the neutrals of DESIGN.md.
      fontFamily: { sans: monospace, mono: monospace },
      boxShadow: { sm: 'none', DEFAULT: 'none', md: 'none', lg: 'none', xl: 'none', '2xl': 'none' },
      colors: {
        ground: 'var(--background)',
        ink: 'var(--ink)',
        soft: 'var(--soft)',
        wash: 'var(--wash)',
        rule: 'var(--rule)',
        primary: 'var(--primary)',
      },
    },
  },
  plugins: [],
}

export default config
