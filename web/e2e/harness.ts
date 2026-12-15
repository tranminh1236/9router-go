/**
 * Harness for the dashboard E2E suite.
 *
 * The suite drives a real `9router-go` binary against a real SQLite file and
 * a real Chromium, because the regressions it exists to catch live in the DOM.
 *
 * Every other gate in this repo is structurally blind to them: `tsc` reads
 * types, `vite build` bundles, the svelte-check ratchet counts diagnostics, and
 * `go test ./...` exercises the HTTP API without ever rendering a component. A
 * destructive action losing its confirmation dialog passes all four. That is not
 * hypothetical — collapsing the API-key row controls into a menu (#224) dropped
 * the `confirm()` on delete and regenerate, and every one of those gates stayed
 * green. The `confirm` assertions below exist so that cannot happen twice.
 */

import { spawn, type ChildProcess } from 'node:child_process'
import { chmodSync, constants, copyFileSync, existsSync, mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { once } from 'node:events'
import { createHmac, randomBytes } from 'node:crypto'
import { createServer } from 'node:net'

import { chromium, type Browser, type Page } from '@playwright/test'

/** Dashboard password for the throwaway instance. */
export const PASSWORD = 'e2e-password'

const REPO_ROOT = resolve(import.meta.dirname, '..', '..')
// The release build appends .exe on Windows and nothing elsewhere; CI runs
// this suite on ubuntu, so the name has to follow the platform or the suite
// only ever works on the machine that wrote it.
// Checked before the spawn, in startDashboard: bun reports a rejected beforeAll
// as a 5s hook timeout followed by an afterAll crash on the undefined handle,
// so one missing file used to read as six failures.
const BINARY = join(REPO_ROOT, process.platform === 'win32' ? '9router-go.exe' : '9router-go')

const LOOPBACK = '127.0.0.1'

export interface Dashboard {
  page: Page
  baseURL: string
  sqlitePath: string
  /** Closes the browser and deletes the throwaway SQLite database. */
  stop: () => Promise<void>
}

/**
 * Boots the gateway on an isolated data dir and logs a Chromium session into
 * the dashboard.
 *
 * `DATA_DIR` rather than `HOME_DIR`: the binary resolves its home directory in
 * `config.ResolveDataDir` and ignores `HOME_DIR`, so a test that set it would
 * boot against the developer's real database.
 *
 * Pass 0 to allocate an ephemeral port, or a fixed port that must be free.
 * The probe below also verifies ownership after the socket is handed to Go.
 */
export async function startDashboard(
  port: number,
  {
    binary = BINARY,
    antigravityPort,
    language = 'en',
    wizard = false,
  }: { binary?: string; antigravityPort?: number; language?: 'en' | 'default'; wizard?: boolean } = {},
): Promise<Dashboard> {
  if (!existsSync(binary)) {
    throw new Error(`gateway binary not found at ${binary}; build it before running the e2e suite`)
  }

  const listenPort = await availablePort(port)
  const sessionSecret = randomBytes(32).toString('hex')
  const dataDir = mkdtempSync(join(tmpdir(), '9router-e2e-'))
  const sqlitePath = join(dataDir, 'data.sqlite')
  const executable = join(dataDir, process.platform === 'win32' ? 'fixture.exe' : 'fixture')
  // The gateway reads .env from both cwd and the executable's directory.
  try {
    copyFileSync(resolve(binary), executable, constants.COPYFILE_FICLONE)
    if (process.platform !== 'win32') chmodSync(executable, 0o700)
  } catch (error) {
    rmSync(dataDir, { recursive: true, force: true })
    throw error
  }
  const windows = process.platform === 'win32' ? process.env.SystemRoot : undefined
  const server = spawn(executable, [], {
    cwd: dataDir,
    env: {
      ...(windows ? { SystemRoot: windows } : {}),
      PATH: windows ? join(windows, 'System32') : '/usr/bin:/bin',
      HOME: dataDir,
      USERPROFILE: dataDir,
      XDG_CONFIG_HOME: join(dataDir, 'config'),
      TMPDIR: dataDir,
      TEMP: dataDir,
      ...(antigravityPort ? { E2E_ANTIGRAVITY_PORT: String(antigravityPort) } : {}),
      DATA_DIR: dataDir,
      DB_PATH: sqlitePath,
      HOST: LOOPBACK,
      PORT: String(listenPort),
      JWT_SECRET: sessionSecret,
      ...(wizard ? {} : { INITIAL_PASSWORD: PASSWORD }),
      // Token savers rewrite the prompt upstream, which would make byte-level
      // assertions on proxied bodies fail for reasons unrelated to this suite.
      RTK_ENABLED: 'false',
      CAVEMAN_ENABLED: 'false',
      PONYTAIL_ENABLED: 'false',
    },
    stdio: 'ignore',
  })

  const baseURL = `http://${LOOPBACK}:${listenPort}`
  const stopped = once(server, 'close').catch(() => undefined)
  let browser: Browser | undefined
  async function stop() {
    try {
      await browser?.close()
    } finally {
      server.kill()
      await stopped
      rmSync(dataDir, { recursive: true, force: true, maxRetries: 3, retryDelay: 100 })
    }
  }

  try {
    await waitForServer(baseURL, server, sessionSecret)
    browser = await chromium.launch()
    const page = await browser.newPage({ viewport: { width: 1440, height: 900 } })
    if (language === 'en') {
      await page.addInitScript(() => {
        if (localStorage.getItem('9router-language') === null) {
          localStorage.setItem('9router-language', 'en')
        }
      })
    }

    await page.goto(`${baseURL}/login`)
    if (wizard) return { page, baseURL, sqlitePath, stop }
    await page.locator('#login-password').fill(PASSWORD)
    await page.getByRole('button', { name: /^(Login|Đăng nhập)$/ }).click()
    await page.waitForURL('**/dashboard/**')
    return { page, baseURL, sqlitePath, stop }
  } catch (error) {
    await stop()
    throw error
  }
}

async function availablePort(port: number): Promise<number> {
  const listener = createServer()
  listener.listen({ host: LOOPBACK, port, exclusive: true })
  try {
    await once(listener, 'listening')
  } catch (error) {
    throw new Error(`Fixture cannot bind ${LOOPBACK}:${port}: ${String(error)}`, { cause: error })
  }
  const address = listener.address()
  await new Promise<void>((resolve, reject) => listener.close((err) => err ? reject(err) : resolve()))
  if (!address || typeof address === 'string') throw new Error('Fixture has no TCP address')
  return address.port
}

/** Authenticate a read-only probe using the secret given only to this child. */
async function waitForServer(baseURL: string, server: ChildProcess, secret: string): Promise<void> {
  const deadline = Date.now() + 30_000
  const iat = Math.floor(Date.now() / 1000)
  const header = Buffer.from(JSON.stringify({ alg: 'HS256', typ: 'JWT' })).toString('base64url')
  const payload = Buffer.from(JSON.stringify({ authenticated: true, iat, exp: iat + 60 })).toString('base64url')
  const signature = createHmac('sha256', secret).update(`${header}.${payload}`).digest('base64url')
  const headers = { Cookie: `auth_token=${header}.${payload}.${signature}` }
  while (Date.now() < deadline) {
    if (server.exitCode !== null || server.signalCode !== null) {
      throw new Error(`Fixture gateway at ${baseURL} exited during boot: ${server.exitCode ?? server.signalCode}`)
    }
    const status = await fetch(`${baseURL}/api/auth/status`, {
      headers, redirect: 'error', signal: AbortSignal.timeout(1_000),
    }).catch(() => null)
    if (status?.ok) {
      const body = await status.json().catch(() => null)
      if (body?.authenticated === true) return
      throw new Error(`Fixture gateway at ${baseURL} did not recognize its bootstrap session`)
    }
    await status?.body?.cancel()
    await delay(200)
  }
  throw new Error(`Fixture gateway at ${baseURL} did not start listening within 30s`)
}

/** Sleeps between gateway boot polls. */
function delay(ms: number): Promise<void> {
  const { promise, resolve } = Promise.withResolvers<void>()
  setTimeout(resolve, ms)
  return promise
}

/**
 * The table row for one key.
 *
 * Scoped with `filter({ hasText })` rather than `getByRole('cell', { name })`:
 * a key's name appears in four cells on the row — the selection checkbox, the
 * name cell, the token cell and the actions cell — so a cell lookup by name
 * matches all four and trips Playwright's strict mode.
 */
export function keyRow(page: Page, keyName: string) {
  return page.getByRole('row').filter({ hasText: keyName })
}

/**
 * Creates a key through the UI and waits for it to appear in whichever list
 * the current viewport renders.
 *
 * Below `md` that list is cards rather than table rows (issue #224), so waiting
 * on `keyRow` alone timed out on every phone-width test.
 */
export async function createKey(page: Page, name: string): Promise<string> {
  await page.getByRole('button', { name: 'Create Key' }).click()
  await page.getByLabel('Key Name').fill(name)
  await page.getByLabel('Key Name').press('Enter')
  await page.getByRole('button', { name: 'Done' }).click()
  await keyCard(page, name)
    .or(keyRow(page, name))
    .first()
    .waitFor()
  return name
}

/**
 * The card for one key, in the list rendered below `md` (issue #224).
 *
 * The counterpart of `keyRow` for the phone-width layout: the list swaps the
 * table for `<li>` cards there, so a test that only knew `keyRow` found
 * nothing at 390px and passed vacuously.
 */
export function keyCard(page: Page, keyName: string) {
  return page.getByRole('listitem').filter({ hasText: keyName })
}

/** Opens the overflow menu on one key row. */
export async function openRowMenu(page: Page, keyName: string): Promise<void> {
  await keyRow(page, keyName)
    .getByRole('button', { name: `Actions for ${keyName}` })
    .click()
}

/**
 * Opens the Usage trend panel on the Overview section and waits for its chart.
 *
 * The panel starts collapsed — a chevron row at the bottom of the page, the
 * way upstream draws it — so the chart, its keyboard stops and its data table
 * are not in the DOM at all until the disclosure is opened. Every assertion
 * about them has to open it first, the way a reader reaches it.
 */
export async function openUsageTrend(page: Page): Promise<void> {
  await page.getByRole('button', { name: 'Toggle Usage trend' }).click()
  await page.getByRole('img', { name: 'Usage trend chart' }).waitFor()
}
