/**
 * robots.txt of app.enclii.dev. A route handler, not a file in `public/`: the
 * production image does not serve `public/` (the Dockerfile copies it outside
 * the directory the standalone server reads).
 */
export const dynamic = 'force-static'

const ROBOTS_TXT = `# app.enclii.dev is the Enclii console and must not appear in search results.
#
# What removes it is the "X-Robots-Tag: noindex, nofollow" header that every
# response carries (instrumentation.ts). A search crawler has to fetch a page to
# read that header, so "User-agent: *" stays open here on purpose: with
# "Disallow: /" the bare address would stay listed.
#
# AI crawlers are refused by name on app, admin and API hosts (ruling R40).
# The public site is https://enclii.dev

User-agent: *
Allow: /

User-agent: ClaudeBot
User-agent: anthropic-ai
User-agent: GPTBot
User-agent: OAI-SearchBot
User-agent: ChatGPT-User
User-agent: PerplexityBot
User-agent: Google-Extended
User-agent: CCBot
User-agent: Applebot-Extended
Disallow: /
`

export function GET(): Response {
  return new Response(ROBOTS_TXT, {
    headers: {
      'Content-Type': 'text/plain; charset=utf-8',
      'Cache-Control': 'public, max-age=3600',
    },
  })
}
