// Every shade of a stock colour family answers with one colour of the palette
// in app/globals.css, so `text-green-400` and `bg-green-500/20` are the green
// lamp and nothing in Dispatch can drift from it (the One Palette Rule).
const shades = [50, 100, 200, 300, 400, 500, 600, 700, 800, 900, 950]
const family = (token) => Object.fromEntries(shades.map((shade) => [shade, `hsl(var(${token}))`]))
const monospace = ['var(--font-geist-mono)', 'ui-monospace', 'SFMono-Regular', 'Menlo', 'Consolas', 'monospace']

/** @type {import('tailwindcss').Config} */
module.exports = {
  // Dispatch is always the night scheme
  darkMode: ['class', '[data-theme="solarpunk"]'],
  content: [
    './pages/**/*.{js,ts,jsx,tsx,mdx}',
    './components/**/*.{js,ts,jsx,tsx,mdx}',
    './app/**/*.{js,ts,jsx,tsx,mdx}',
    // The shared controls: without this a size or variant no page happens to
    // spell out, such as the large button, has no styles.
    '../../packages/ui-components/src/components/ui/!(*.stories).tsx',
  ],
  theme: {
    extend: {
      // One monospace family for everything (see DESIGN.md).
      fontFamily: { sans: monospace, mono: monospace },
      colors: {
        // =================================================================
        // SEMANTIC COLORS
        // =================================================================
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
        popover: {
          DEFAULT: 'hsl(var(--popover))',
          foreground: 'hsl(var(--popover-foreground))',
        },
        card: {
          DEFAULT: 'hsl(var(--card))',
          foreground: 'hsl(var(--card-foreground))',
        },

        // =================================================================
        // STOCK FAMILIES, ANSWERED FROM THE PALETTE
        // =================================================================
        green: family('--status-success'),
        emerald: family('--status-success'),
        amber: family('--status-warning'),
        yellow: family('--status-warning'),
        orange: family('--status-warning'),
        red: family('--status-error'),
        blue: family('--status-info'),
        cyan: family('--status-info'),
        gray: family('--status-neutral'),
        purple: family('--kind-violet'),

        // =================================================================
        // SEMANTIC STATUS COLORS (Dispatch-specific)
        // =================================================================
        status: {
          success: {
            DEFAULT: 'hsl(var(--status-success))',
            foreground: 'hsl(var(--status-success-foreground))',
            muted: 'hsl(var(--status-success-muted))',
            'muted-foreground': 'hsl(var(--status-success-muted-foreground))',
          },
          warning: {
            DEFAULT: 'hsl(var(--status-warning))',
            foreground: 'hsl(var(--status-warning-foreground))',
            muted: 'hsl(var(--status-warning-muted))',
            'muted-foreground': 'hsl(var(--status-warning-muted-foreground))',
          },
          error: {
            DEFAULT: 'hsl(var(--status-error))',
            foreground: 'hsl(var(--status-error-foreground))',
            muted: 'hsl(var(--status-error-muted))',
            'muted-foreground': 'hsl(var(--status-error-muted-foreground))',
          },
          info: {
            DEFAULT: 'hsl(var(--status-info))',
            foreground: 'hsl(var(--status-info-foreground))',
            muted: 'hsl(var(--status-info-muted))',
            'muted-foreground': 'hsl(var(--status-info-muted-foreground))',
          },
          neutral: {
            DEFAULT: 'hsl(var(--status-neutral))',
            foreground: 'hsl(var(--status-neutral-foreground))',
            muted: 'hsl(var(--status-neutral-muted))',
            'muted-foreground': 'hsl(var(--status-neutral-muted-foreground))',
          },
        },
      },
      borderRadius: {
        lg: 'var(--radius)',
        md: 'calc(var(--radius) - 2px)',
        sm: 'calc(var(--radius) - 4px)',
      },
      // Flat by design (see DESIGN.md). Focus rings are unaffected; Tailwind
      // draws those separately.
      boxShadow: { sm: 'none', DEFAULT: 'none', md: 'none', lg: 'none', xl: 'none', '2xl': 'none' },
    },
  },
  plugins: [],
};
