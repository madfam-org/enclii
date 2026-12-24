const monospace = ['var(--font-geist-mono)', 'ui-monospace', 'SFMono-Regular', 'Menlo', 'Consolas', 'monospace']

/** @type {import('tailwindcss').Config} */
module.exports = {
  darkMode: ['class', '[data-theme="dark"]'],
  content: [
    './pages/**/*.{js,ts,jsx,tsx,mdx}',
    './components/**/*.{js,ts,jsx,tsx,mdx}',
    './app/**/*.{js,ts,jsx,tsx,mdx}',
  ],
  theme: {
    extend: {
      // One monospace family for everything (see DESIGN.md).
      fontFamily: { sans: monospace, mono: monospace },
      colors: {
        border: 'hsl(var(--border))',
        input: 'hsl(var(--input))',
        ring: 'hsl(var(--ring))',
        background: 'hsl(var(--background))',
        foreground: 'hsl(var(--foreground))',
        primary: {
          DEFAULT: 'hsl(var(--primary))',
          foreground: 'hsl(var(--primary-foreground))',
        },
        secondary: {
          DEFAULT: 'hsl(var(--secondary))',
          foreground: 'hsl(var(--secondary-foreground))',
        },
        destructive: {
          DEFAULT: 'hsl(var(--destructive))',
          foreground: 'hsl(var(--destructive-foreground))',
        },
        muted: {
          DEFAULT: 'hsl(var(--muted))',
          foreground: 'hsl(var(--muted-foreground))',
        },
        accent: {
          DEFAULT: 'hsl(var(--accent))',
          foreground: 'hsl(var(--accent-foreground))',
        },
        card: {
          DEFAULT: 'hsl(var(--card))',
          foreground: 'hsl(var(--card-foreground))',
        },
        // Status-specific colors
        status: {
          operational: {
            DEFAULT: 'hsl(var(--status-operational))',
            foreground: 'hsl(var(--status-operational-foreground))',
            muted: 'hsl(var(--status-operational-muted))',
          },
          degraded: {
            DEFAULT: 'hsl(var(--status-degraded))',
            foreground: 'hsl(var(--status-degraded-foreground))',
            muted: 'hsl(var(--status-degraded-muted))',
          },
          outage: {
            DEFAULT: 'hsl(var(--status-outage))',
            foreground: 'hsl(var(--status-outage-foreground))',
            muted: 'hsl(var(--status-outage-muted))',
          },
          maintenance: {
            DEFAULT: 'hsl(var(--status-maintenance))',
            foreground: 'hsl(var(--status-maintenance-foreground))',
            muted: 'hsl(var(--status-maintenance-muted))',
          },
        },
      },
      borderRadius: {
        lg: 'var(--radius)',
        md: 'calc(var(--radius) - 2px)',
        sm: 'calc(var(--radius) - 4px)',
      },
      // Flat by design (see DESIGN.md).
      boxShadow: { sm: 'none', DEFAULT: 'none', md: 'none', lg: 'none', xl: 'none', '2xl': 'none' },
    },
  },
  plugins: [],
}
