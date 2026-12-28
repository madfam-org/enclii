/**
 * Keeps app.enclii.dev, the platform's console, out of search engines: every
 * response this server sends carries `X-Robots-Tag: noindex, nofollow`.
 *
 * It listens to Node's own HTTP server because nothing inside Next sees every
 * response: `middleware.ts` skips `/_next/static`, and `headers()` in
 * `next.config.js` skips the 308s Next answers by itself (`/login/`).
 *
 * The public hosts are other images (apps/landing, apps/docs-site, apps/status)
 * and must stay indexable: do not copy this file there. They are also exempt by
 * name, because `.enclii.yml` lists enclii.dev as a domain of this service; if a
 * route ever sent one of them here, the header must not follow. Any other host
 * is a console address and gets the header.
 */
const PUBLIC_HOSTS = new Set([
  'enclii.dev',
  'www.enclii.dev',
  'docs.enclii.dev',
  'status.enclii.dev',
])

export async function register() {
  // Next also compiles this file for the edge runtime, which has no Node modules.
  if (process.env.NEXT_RUNTIME === 'nodejs') {
    const { subscribe } = await import('node:diagnostics_channel')
    subscribe('http.server.request.start', (message) => {
      const { request, response } = message as {
        request: import('node:http').IncomingMessage
        response: import('node:http').ServerResponse
      }
      // "Enclii.dev:443" and "enclii.dev." name the same host as "enclii.dev".
      const host = (request.headers.host ?? '').toLowerCase().replace(/:\d+$/, '').replace(/\.$/, '')
      if (!PUBLIC_HOSTS.has(host)) {
        response.setHeader('X-Robots-Tag', 'noindex, nofollow')
      }
    })
  }
}
