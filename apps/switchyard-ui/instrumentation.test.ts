/** @jest-environment node */
import { existsSync, readFileSync } from 'node:fs'
import { createServer, get, type IncomingMessage, type Server } from 'node:http'
import type { AddressInfo } from 'node:net'
import { join } from 'node:path'
import { NextRequest } from 'next/server'
import { GET as robots } from './app/robots.txt/route'
import { register } from './instrumentation'
import { middleware } from './middleware'

const HEADER = 'x-robots-tag'
const NOINDEX = 'noindex, nofollow'
const originalRuntime = process.env.NEXT_RUNTIME
let server: Server

/** A real HTTP server: this app's middleware first, then the answers Next gives without it. */
beforeAll(async () => {
  server = createServer(async (request, response) => {
    const path = request.url!
    if (path === '/login/') return void response.writeHead(308, { Location: '/login' }).end()
    if (path === '/_next/static/chunk.js') return void response.writeHead(200).end('1')
    if (path === '/_next/static/missing.js') return void response.writeHead(404).end('Not Found')
    const passed = await middleware(new NextRequest(`https://app.enclii.dev${path}`))
    const answer = path === '/robots.txt' && passed.headers.has('x-middleware-next') ? robots() : passed
    response.writeHead(answer.status, Object.fromEntries(answer.headers)).end(await answer.text())
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
})

afterAll(async () => {
  if (originalRuntime === undefined) delete process.env.NEXT_RUNTIME
  else process.env.NEXT_RUNTIME = originalRuntime
  await new Promise((resolve) => server.close(resolve))
})

const read = (path: string, host = 'app.enclii.dev') =>
  new Promise<IncomingMessage>((resolve, reject) => {
    const { port } = server.address() as AddressInfo
    get({ host: '127.0.0.1', port, path, agent: false, headers: { Host: host } }, (response) =>
      resolve(response.resume()),
    ).on('error', reject)
  })

// Order matters: the subscription lasts for the life of the process.
it('adds nothing before the Node server registers it, nor in the edge runtime', async () => {
  expect((await read('/login')).headers[HEADER]).toBeUndefined()
  process.env.NEXT_RUNTIME = 'edge'
  await register()
  expect((await read('/login')).headers[HEADER]).toBeUndefined()
})

describe('once registered', () => {
  beforeAll(async () => {
    process.env.NEXT_RUNTIME = 'nodejs'
    await register()
  })

  it.each([
    ['a page', '/login', 200],
    ['robots.txt', '/robots.txt', 200],
    ['a trailing-slash redirect Next answers by itself', '/login/', 308],
    ['a static file, which the middleware never sees', '/_next/static/chunk.js', 200],
    ['a missing static file', '/_next/static/missing.js', 404],
    ['the 401 of an API path without a session', '/api/projects', 401],
  ])('marks %s on app.enclii.dev', async (_name, path, status) => {
    const response = await read(path)
    expect(response.statusCode).toBe(status)
    expect(response.headers[HEADER]).toBe(NOINDEX)
  })

  it.each(['app.enclii.dev:443', 'APP.enclii.dev', 'preview-1.enclii.dev', 'localhost:4201'])(
    'marks the console under the address %s',
    async (host) => {
      expect((await read('/login', host)).headers[HEADER]).toBe(NOINDEX)
    },
  )

  it.each([
    'enclii.dev',
    'www.enclii.dev',
    'docs.enclii.dev',
    'status.enclii.dev',
    'Enclii.dev:443',
    'enclii.dev.',
  ])('never marks the public host %s', async (host) => {
    for (const path of ['/login', '/login/', '/_next/static/chunk.js', '/robots.txt']) {
      expect((await read(path, host)).headers[HEADER]).toBeUndefined()
    }
  })
})

it('stays out of the apps that serve the public hosts', () => {
  for (const app of ['landing', 'docs-site', 'status']) {
    expect(existsSync(join(__dirname, '..', app))).toBe(true)
    expect(existsSync(join(__dirname, '..', app, 'instrumentation.ts'))).toBe(false)
  }
  for (const config of ['landing/next.config.ts', 'status/next.config.ts']) {
    expect(readFileSync(join(__dirname, '..', config), 'utf8')).not.toMatch(/x-robots-tag/i)
  }
})

describe('robots.txt', () => {
  it('answers as text, without a session', async () => {
    const passed = await middleware(new NextRequest('https://app.enclii.dev/robots.txt'))
    expect(passed.headers.get('x-middleware-next')).toBe('1')
    expect(robots().status).toBe(200)
    expect(robots().headers.get('content-type')).toBe('text/plain; charset=utf-8')
  })

  it('leaves search crawlers open and refuses the nine AI crawlers by name', async () => {
    // Groups are separated by blank lines; comments are not rules.
    const groups = (await robots().text())
      .replace(/^#.*\n/gm, '')
      .split(/\n\s*\n/)
      .map((group) => group.trim())
      .filter(Boolean)
    expect(groups).toEqual([
      'User-agent: *\nAllow: /',
      [
        ...[
          'ClaudeBot',
          'anthropic-ai',
          'GPTBot',
          'OAI-SearchBot',
          'ChatGPT-User',
          'PerplexityBot',
          'Google-Extended',
          'CCBot',
          'Applebot-Extended',
        ].map((name) => `User-agent: ${name}`),
        'Disallow: /',
      ].join('\n'),
    ])
  })
})
