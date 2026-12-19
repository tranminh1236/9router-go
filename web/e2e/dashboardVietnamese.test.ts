import { afterAll, beforeAll, expect, test } from 'bun:test'
import { expect as browserExpect } from '@playwright/test'
import { Database } from 'bun:sqlite'
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { PASSWORD, startDashboard, type Dashboard } from './harness'

const timeout = 30_000
const shots = process.env.PARITY_UI_SHOTS
let app: Dashboard

beforeAll(async () => {
  app = await startDashboard(0, {
    binary: process.env.PARITY_UI_BINARY,
    language: 'default',
  })
  if (shots) mkdirSync(shots, { recursive: true })
}, timeout)

afterAll(async () => {
  await app?.stop()
})

test('a fresh Vietnamese dashboard remembers English and keeps the same route', async () => {
  const { page, baseURL } = app
  await page.goto(baseURL + '/dashboard/keys')
  expect(await page.locator('html').getAttribute('lang')).toBe('vi')
  await browserExpect(page.getByText('Chưa có khóa API', { exact: true })).toBeVisible()
  await page.getByRole('combobox', { name: 'Ngôn ngữ' }).selectOption('en')
  await browserExpect(page.getByText('No API keys yet', { exact: true })).toBeVisible()
  await page.reload()
  expect(page.url()).toBe(baseURL + '/dashboard/keys')
  expect(await page.locator('html').getAttribute('lang')).toBe('en')
  await browserExpect(page.getByRole('button', { name: 'Create Key' })).toBeVisible()
  await page.getByRole('combobox', { name: 'Language' }).selectOption('vi')
}, timeout)

test('Token Saver localizes the active preset disclosure at 390px', async () => {
  const { page, baseURL } = app
  await page.setViewportSize({ width: 390, height: 850 })
  try {
    await page.goto(baseURL + '/dashboard/token-saver')
    const vietnamese = 'Bộ mẫu đang dùng sẽ được gửi đến nhà cung cấp AI. Không nhập thông tin bí mật.'
    const english = 'The active preset is sent to AI providers. Do not include secrets.'
    await browserExpect(page.getByText(vietnamese, { exact: true })).toBeVisible()
    await page.getByRole('combobox', { name: 'Ngôn ngữ' }).selectOption('en')
    await browserExpect(page.getByText(english, { exact: true })).toBeVisible()
    await page.getByRole('combobox', { name: 'Language' }).selectOption('vi')
    await browserExpect(page.getByText(vietnamese, { exact: true })).toBeVisible()
  } finally {
    await page.setViewportSize({ width: 1440, height: 900 })
  }
}, timeout)

test('the Combo editor localizes in place and the saved fallback order follows the keyboard', async () => {
  const { page, baseURL } = app
  const name = 'fixture-fallback'
  const first = 'deepseek/deepseek-chat'
  const second = 'groq/llama-3.3-70b-versatile'
  const created = await page.request.post(baseURL + '/api/combos', {
    data: { name, kind: 'llm', models: [first, second], strategy: 'fallback' },
  })
  expect(created.ok()).toBe(true)
  await page.goto(baseURL + '/dashboard/combos')
  await page.getByRole('button', { name: 'Thao tác với combo' }).click()
  await page.getByText('Sửa', { exact: true }).click()

  const dialog = page.getByRole('dialog', { name: 'Sửa combo' })
  const selector = dialog.getByRole('combobox', { name: 'Ngôn ngữ' })
  await selector.selectOption('en')
  const english = page.getByRole('dialog', { name: 'Edit Combo' })
  await browserExpect(english.getByLabel('Combo Name')).toHaveValue(name)
  await english.getByRole('combobox', { name: 'Language' }).selectOption('vi')
  const reorder = dialog.getByRole('button', { name: 'Chuyển ' + second + ' lên' })
  await reorder.focus()
  await page.keyboard.press('Enter')
  if (shots) await dialog.screenshot({ path: join(shots, 'go-combo-dialog-vi.png') })
  await dialog.getByRole('button', { name: 'Lưu', exact: true }).click()
  await browserExpect(dialog).toHaveCount(0)
  await page.reload()

  const response = await page.request.get(baseURL + '/api/combos')
  expect(response.ok()).toBe(true)
  const payload = await response.json()
  const combos = Array.isArray(payload) ? payload : payload.combos
  const saved = combos.find((combo: { name: string }) => combo.name === name)
  expect(typeof saved.models === 'string' ? JSON.parse(saved.models) : saved.models).toEqual([second, first])
}, timeout)

test('the shell fits four widths, restores focus on Escape, and respects reduced motion', async () => {
  const { page, baseURL } = app
  await page.route('**/api/cli-tools/all-statuses', (route) => route.fulfill({ json: {} }))
  await page.emulateMedia({ reducedMotion: 'reduce' })
  for (const width of [360, 390, 768, 1280]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto(baseURL + '/dashboard/cli-tools')
    const menu = page.getByRole('button', { name: 'Mở hoặc đóng menu' })
    if (width < 1024) {
      await menu.focus()
      await page.keyboard.press('Enter')
      const nav = page.getByRole('navigation', { name: 'Điều hướng chính' })
      await browserExpect(nav.locator('a').first()).toBeFocused()
      const drawer = page.getByRole('dialog', { name: 'Điều hướng chính' })
      for (const key of ['Shift+Tab', 'Shift+Tab', 'Tab', 'Tab']) {
        await page.keyboard.press(key)
        expect(await drawer.evaluate((el) => el.contains(document.activeElement))).toBe(true)
      }
      await page.keyboard.press('Escape')
      await browserExpect(menu).toBeFocused()
      await browserExpect(nav).toBeHidden()
    }
    const main = page.getByRole('main')
    await browserExpect(main.getByRole('heading', { name: 'Công cụ CLI và IDE' })).toBeVisible()
    expect(await main.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
    expect(await page.locator('header').first().evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
    if (shots && [390, 1280].includes(width)) {
      await page.screenshot({ path: join(shots, `go-cli-${width}-dark-vi.png`) })
    }
  }

  await page.evaluate(() => localStorage.setItem('9router-theme', 'light'))
  await page.reload()
  await browserExpect(page.locator('html')).toHaveClass(/\blight\b/)
  expect(await page.evaluate(() => matchMedia('(prefers-reduced-motion: reduce)').matches)).toBe(true)
  if (shots) await page.screenshot({ path: join(shots, 'go-cli-1280-light-vi.png') })
}, timeout)

test('quota displays a mock rate limit and refreshes the same account', async () => {
  const { page, baseURL } = app
  const seeded = await page.request.post(baseURL + '/api/connections', {
    data: { provider: 'antigravity', authType: 'oauth', name: 'Fixture Quota' },
  })
  expect(seeded.ok()).toBe(true)
  const connection = await seeded.json()
  const id = connection.id ?? connection.connection?.id
  expect(id).toBeTruthy()

  await page.route(`**/api/usage/${id}*`, (route) => {
    if (!new URL(route.request().url()).searchParams.has('force')) {
      return route.fulfill({ status: 429, json: { error: 'Rate limited' } })
    }
    return route.fulfill({
      json: { quotas: { fixture: { displayName: 'Fixture quota 5h', used: 2, total: 10, remainingPercentage: 80 } } },
    })
  })
  await page.goto(baseURL + '/dashboard/quota')
  await browserExpect(page.getByRole('alert')).toContainText('Đã chạm giới hạn tần suất')
  await page.getByRole('button', { name: 'Làm mới hạn mức', exact: true }).click()
  await browserExpect(page.getByText('Fixture quota 5h')).toBeVisible()
  await browserExpect(page.getByText('80%', { exact: true })).toBeVisible()
  await browserExpect(page.getByRole('button', { name: 'Trang tài khoản tiếp theo' })).toHaveCount(0)
  if (shots) await page.getByRole('main').screenshot({ path: join(shots, 'go-quota-light-vi.png') })
}, timeout)

test('brand reflects the running binary baseline in VI and EN', async () => {
  const { page, baseURL } = app
  const expected = process.env.PARITY_EXPECT_NODE_TAG || ''
  await page.goto(baseURL + '/dashboard/profile')
  const response = await page.request.get(baseURL + '/api/version')
  expect(response.ok()).toBe(true)
  const build = await response.json() as { currentVersion: string; nodeTag?: string; nodeSha?: string }
  expect(build.nodeTag || '').toBe(expected)
  await browserExpect(page.getByTestId('brand-go-version')).toHaveText(`Go v${build.currentVersion}`)
  await browserExpect(page.getByTestId('brand-node-baseline')).toHaveText(expected ? `Mốc Node: ${expected}` : 'Chưa có mốc Node của bản dựng')
  await page.getByRole('combobox', { name: 'Ngôn ngữ' }).selectOption('en')
  await browserExpect(page.getByTestId('brand-node-baseline')).toHaveText(expected ? `Node baseline: ${expected}` : 'Node baseline unavailable')
  await page.getByRole('combobox', { name: 'Language' }).selectOption('vi')
}, timeout)

test('About uses binary Node metadata and a truthful fallback in VI and EN', async () => {
  const { page, baseURL } = app
  await page.route('**/api/version', (route) => route.fulfill({
    json: { currentVersion: '1.9.19-exp.1', releaseTag: 'v0.6.1', buildSha: 'fixture-go-sha', nodeTag: 'v0.6.1', nodeSha: '2fb8f56fc8c3ea1a6c583e13a6dd46f8788563ce' },
  }))
  await page.goto(baseURL + '/dashboard/profile')
  await browserExpect(page.getByRole('heading', { name: 'Giới thiệu' })).toBeVisible()
  await browserExpect(page.getByText('fixture-go-sha')).toBeVisible()
  await browserExpect(page.getByTestId('brand-go-version')).toHaveText('Go v1.9.19-exp.1')
  await browserExpect(page.getByTestId('brand-node-baseline')).toHaveText('Mốc Node: v0.6.1')
  await browserExpect(page.getByText('v0.6.1')).toHaveCount(3)
  await browserExpect(page.getByRole('link', { name: '2fb8f56fc8c3ea1a6c583e13a6dd46f8788563ce' })).toBeVisible()
  await page.getByRole('combobox', { name: 'Ngôn ngữ' }).selectOption('en')
  await browserExpect(page.getByTestId('brand-node-baseline')).toHaveText('Node baseline: v0.6.1')
  await page.getByRole('combobox', { name: 'Language' }).selectOption('vi')
  await page.unroute('**/api/version')
  await page.route('**/api/version', (route) => route.fulfill({ json: { currentVersion: '1.9.19-exp.1' } }))
  await page.reload()
  await browserExpect(page.getByTestId('brand-node-baseline')).toHaveText('Chưa có mốc Node của bản dựng')
  await browserExpect(page.getByText('Chưa có mốc Node của bản dựng')).toHaveCount(3)
  await page.evaluate(() => localStorage.setItem('9router-language', 'en'))
  await page.reload()
  await browserExpect(page.getByTestId('brand-node-baseline')).toHaveText('Node baseline unavailable')
  await browserExpect(page.getByText('Node baseline unavailable')).toHaveCount(3)
  await page.getByRole('combobox', { name: 'Language' }).selectOption('vi')
}, timeout)

test('OAuth denial and unavailable usage are announced without outbound requests', async () => {
  const { page, baseURL } = app
  await page.goto(baseURL + '/callback?error=access_denied')
  await browserExpect(page.getByRole('alert')).toContainText('Đăng nhập thất bại: access_denied')
  await page.route('**/api/usage/stats**', (route) => route.fulfill({
    status: 503,
    json: { error: 'fixture-unavailable' },
  }))
  await page.goto(baseURL + '/dashboard/usage')
  await browserExpect(page.getByRole('alert')).toContainText('Không thể tải số liệu sử dụng')
  await browserExpect(page.getByRole('button', { name: 'Thử lại', exact: true })).toBeVisible()
  await page.unroute('**/api/usage/stats**')
}, timeout)

test('each Combo focus scope contains Tab and restores its own trigger', async () => {
  const { page, baseURL } = app
  for (const width of [390, 1280]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto(baseURL + '/dashboard/combos')
    const create = page.getByRole('button', { name: /Tạo combo/ }).first()
    await create.press('Enter')
    const parent = page.getByRole('dialog', { name: 'Tạo combo' })
    await browserExpect(parent).toBeVisible()
    for (const key of ['Shift+Tab', 'Tab', 'Tab']) {
      await page.keyboard.press(key)
      expect(await parent.evaluate((el) => el.contains(document.activeElement))).toBe(true)
    }
    const openPicker = parent.getByRole('button', { name: 'Thêm mô hình thủ công' })
    await openPicker.press('Enter')
    const picker = page.getByRole('dialog', { name: 'Thêm mô hình vào combo' })
    await browserExpect(picker.getByRole('textbox')).toBeFocused()
    await page.keyboard.press('Shift+Tab')
    await page.keyboard.press('Tab')
    expect(await picker.evaluate((el) => el.contains(document.activeElement))).toBe(true)
    await page.keyboard.press('Escape')
    await browserExpect(picker).toHaveCount(0)
    await browserExpect(openPicker).toBeFocused()
    await page.keyboard.press('Escape')
    await browserExpect(parent).toHaveCount(0)
    await browserExpect(create).toBeFocused()

    const actions = page.getByRole('button', { name: 'Thao tác với combo' })
    await actions.click()
    await page.getByRole('menuitem', { name: 'Sửa', exact: true }).click()
    const edit = page.getByRole('dialog', { name: 'Sửa combo' })
    await browserExpect(edit).toBeVisible()
    await page.keyboard.press('Escape')
    await browserExpect(actions).toBeFocused()
  }
}, timeout)

test('bulk key preview and full or partial results switch languages without changing values', async () => {
  const { page, baseURL } = app
  const creates: { name: string; machineId: string }[] = []
  await page.route('**/api/keys', async (route) => {
    if (route.request().method() !== 'POST') return route.continue()
    const payload = route.request().postDataJSON()
    creates.push({ name: payload.name, machineId: payload.machineId })
    if (payload.name === 'reject-fixture') {
      return route.fulfill({ status: 503, json: { error: 'fixture raw detail' } })
    }
    return route.fulfill({ json: { key: 'fixture-' + payload.machineId } })
  })
  for (const batch of [['Tên A | machine-A'], ['Tên B | machine-B', 'Tên C | machine-C'], ['Tên D | machine-D', 'reject-fixture | machine-E']]) {
    await page.goto(baseURL + '/dashboard/keys')
    await page.getByRole('button', { name: 'Tạo khóa', exact: true }).click()
    const form = page.getByRole('dialog', { name: 'Tạo khóa API' })
    await form.getByRole('button', { name: 'Hàng loạt' }).click()
    const input = form.getByRole('textbox', { name: /Mỗi dòng một khóa/ })
    await input.fill('fixture | invalid | extra')
    await browserExpect(form.getByText(/^Dòng 1:/)).toBeVisible()
    await input.fill(batch.join('\n'))
    await browserExpect(form.getByText(`Sẽ tạo ${batch.length} khóa`)).toBeVisible()
    await form.getByRole('combobox', { name: 'Ngôn ngữ' }).selectOption('en')
    const english = page.getByRole('dialog', { name: 'Create API Key' })
    await browserExpect(english.getByRole('textbox', { name: /One key per line/ })).toHaveValue(batch.join('\n'))
    await english.getByRole('button', { name: 'Create keys' }).click()
    const count = batch.some((line) => line.startsWith('reject')) ? 1 : batch.length
    const result = page.getByRole('dialog', { name: count === 1 ? '1 API Key Created' : '2 API Keys Created' })
    await result.getByRole('combobox', { name: 'Language' }).selectOption('vi')
    const vietnamese = page.getByRole('dialog', { name: `Đã tạo ${count} khóa API` })
    await browserExpect(vietnamese.getByText('fixture-' + batch[0].split(' | ')[1], { exact: true })).toBeVisible()
    if (count < batch.length) {
      await browserExpect(vietnamese.getByRole('alert')).toContainText('Đã tạo 1/2 khóa')
      await browserExpect(vietnamese.getByRole('alert')).toContainText('fixture raw detail')
    }
    await vietnamese.getByRole('button', { name: 'Xong', exact: true }).click()
  }
  expect(creates).toEqual([
    { name: 'Tên A', machineId: 'machine-A' }, { name: 'Tên B', machineId: 'machine-B' },
    { name: 'Tên C', machineId: 'machine-C' }, { name: 'Tên D', machineId: 'machine-D' },
    { name: 'reject-fixture', machineId: 'machine-E' },
  ])
  await page.unroute('**/api/keys')
}, timeout)

for (const variant of [
  { bulk: false, escape: false },
  { bulk: false, escape: true },
  { bulk: true, escape: false },
  { bulk: true, escape: true },
] as const) {
  test(`the Go fixture restores the first key opener after ${variant.bulk ? 'bulk' : 'single'} creation and ${variant.escape ? 'Escape' : 'Done'}`, async () => {
    const fixture = await startDashboard(0, {
      binary: process.env.PARITY_UI_BINARY,
      language: 'default',
    })
    try {
      const { page, baseURL } = fixture
      await page.setViewportSize({ width: 390, height: 850 })
      await page.goto(baseURL + '/dashboard/keys')
      const opener = page.getByRole('button', { name: 'Tạo khóa', exact: true })
      await browserExpect(page.getByText('Chưa có khóa API', { exact: true })).toBeVisible()
      await opener.press('Enter')
      const form = page.getByRole('dialog', { name: 'Tạo khóa API', exact: true })
      await browserExpect(form.locator('#key-name-input')).toBeFocused()
      const names = variant.bulk ? ['Fixture First Bulk', 'Fixture Second Bulk'] : ['Fixture Single']
      if (variant.bulk) {
        await form.getByRole('button', { name: 'Hàng loạt', exact: true }).click()
        await form.locator('#bulk-keys-input').fill(names.join('\n'))
        await form.getByRole('button', { name: 'Tạo khóa', exact: true }).click()
      } else {
        await form.locator('#key-name-input').fill(names[0])
        await form.getByRole('button', { name: 'Tạo', exact: true }).click()
      }
      const title = variant.bulk ? 'Đã tạo 2 khóa API' : 'Đã tạo khóa API'
      const result = page.getByRole('dialog', { name: title, exact: true })
      await browserExpect(result.getByRole('heading', { name: title })).toBeFocused()
      await browserExpect(page.getByRole('dialog')).toHaveCount(1)
      await browserExpect(form).toHaveCount(0)
      const response = await page.request.get(baseURL + '/api/keys')
      expect(response.ok()).toBe(true)
      const body = await response.json()
      const keys = Array.isArray(body) ? body : body.keys
      expect(keys.map((key: { name: string }) => key.name).sort()).toEqual(names)
      if (variant.escape) await page.keyboard.press('Escape')
      else await result.getByRole('button', { name: 'Xong', exact: true }).click()
      await browserExpect(page.getByRole('dialog')).toHaveCount(0)
      for (const name of names) await browserExpect(page.getByText(name, { exact: true }).filter({ visible: true })).toBeVisible()
      await browserExpect(opener).toBeFocused()
    } finally {
      await fixture.stop()
    }
  }, timeout)
}

test('Usage distinguishes the first failure, stale period, and successful retry', async () => {
  const { page, baseURL } = app
  let fail = true
  let requests = 17
  await page.route('**/api/usage/stats**', (route) => route.fulfill(fail
    ? { status: 503, json: { error: 'fixture usage detail' } }
    : { json: { totalRequests: requests, totalErrors: 0, byProvider: {} } }))
  await page.goto(baseURL + '/dashboard/usage')
  const alert = page.getByRole('alert')
  await browserExpect(alert).toContainText('Không thể tải số liệu sử dụng')
  await browserExpect(alert).not.toContainText('lần tải thành công')
  await browserExpect(page.getByText('Tổng yêu cầu', { exact: true })).toHaveCount(0)

  fail = false
  await alert.getByRole('button', { name: 'Thử lại' }).click()
  await browserExpect(alert).toHaveCount(0)
  await browserExpect(page.getByText('17', { exact: true }).first()).toBeVisible()
  fail = true
  await browserExpect(alert).toContainText('lần tải thành công gần nhất', { timeout: 8_000 })
  await browserExpect(alert).toContainText('Hôm nay')
  await page.getByRole('button', { name: 'Hôm nay', exact: true }).click()
  await page.getByRole('option', { name: '7 ngày qua' }).click()
  await browserExpect(alert).toContainText('khoảng “7 ngày qua”')
  await browserExpect(alert).toContainText('khoảng “Hôm nay”')
  await page.getByRole('combobox', { name: 'Ngôn ngữ' }).selectOption('en')
  await browserExpect(alert).toContainText('last successful read for Today')
  await page.getByRole('combobox', { name: 'Language' }).selectOption('vi')
  fail = false
  requests = 28
  await alert.getByRole('button', { name: 'Thử lại' }).click()
  await browserExpect(alert).toHaveCount(0)
  await browserExpect(page.getByText('28', { exact: true }).first()).toBeVisible()
  await page.unroute('**/api/usage/stats**')
}, timeout)

test('Usage hides a previous 503 during a slow period change and renders the new 200', async () => {
  const { page, baseURL } = app
  const matched = '**/api/usage/stats**'
  const nextPeriod = Promise.withResolvers<void>()
  const allowSuccess = Promise.withResolvers<void>()
  await page.route(matched, async (route) => {
    if (new URL(route.request().url()).searchParams.get('period') !== '7d') {
      return route.fulfill({ status: 503, json: { error: 'fixture previous period unavailable' } })
    }
    nextPeriod.resolve()
    await allowSuccess.promise
    return route.fulfill({ json: { totalRequests: 42 } })
  })
  try {
    await page.goto(baseURL + '/dashboard/usage')
    await browserExpect(page.getByRole('alert')).toContainText('fixture previous period unavailable')
    await page.getByRole('button', { name: 'Hôm nay', exact: true }).click()
    await page.getByRole('option', { name: '7 ngày qua' }).click()
    await nextPeriod.promise
    await browserExpect(page.getByRole('status').filter({ hasText: '7 ngày qua' })).toBeVisible()
    await browserExpect(page.getByRole('alert')).toHaveCount(0)
    await browserExpect(page.getByText('fixture previous period unavailable')).toHaveCount(0)
    allowSuccess.resolve()
    await browserExpect(page.getByText('42', { exact: true }).first()).toBeVisible()
    await browserExpect(page.getByRole('alert')).toHaveCount(0)
  } finally {
    allowSuccess.resolve()
    await page.unroute(matched)
  }
}, timeout)

test('fixture gateway ignores inherited database paths and writes to scratch SQLite', async () => {
  const dir = mkdtempSync(join(tmpdir(), '9router-db-sentinel-'))
  const sentinel = join(dir, 'sentinel.sqlite')
  const fixture = new Database(sentinel)
  fixture.run('CREATE TABLE sentinel (note TEXT)')
  fixture.close()
  const name = process.platform === 'win32' ? '9router-go.exe' : '9router-go'
  const withDotenv = join(dir, name)
  copyFileSync(process.env.PARITY_UI_BINARY ?? resolve(import.meta.dirname, '../..', name), withDotenv)
  writeFileSync(join(dir, '.env'), `DATABASE_URL=${JSON.stringify(sentinel)}\n`)
  const original = readFileSync(sentinel)
  const previous = { DB_PATH: process.env.DB_PATH, DATABASE_URL: process.env.DATABASE_URL }
  let isolated: Dashboard | undefined
  try {
    process.env.DB_PATH = sentinel
    process.env.DATABASE_URL = sentinel
    isolated = await startDashboard(0, { binary: withDotenv })
    const response = await isolated.page.request.post(isolated.baseURL + '/api/keys', { data: { name: 'sqlite-isolation-fixture' } })
    expect(response.ok()).toBe(true)
    const database = new Database(isolated.sqlitePath, { readonly: true })
    try {
      expect(database.query("SELECT name FROM apiKeys WHERE name = 'sqlite-isolation-fixture'").get())
        .toEqual({ name: 'sqlite-isolation-fixture' })
    } finally {
      database.close()
    }
    expect(readFileSync(sentinel).equals(original)).toBe(true)
  } finally {
    for (const [key, value] of Object.entries(previous)) {
      if (value === undefined) delete process.env[key]
      else process.env[key] = value
    }
    await isolated?.stop()
    rmSync(dir, { recursive: true, force: true })
  }
}, timeout)

test('quota list retry and provider 401 keep the dashboard signed in until its session expires', async () => {
  const { page, baseURL } = app
  const connections = await (await page.request.get(baseURL + '/api/connections')).json()
  const account = (Array.isArray(connections) ? connections : connections.connections)
    .find((item: { name: string }) => item.name === 'Fixture Quota')
  expect(account?.id).toBeTruthy()
  const quotaUrl = `**/api/usage/${account.id}*`
  await page.unroute(quotaUrl)
  await page.route(quotaUrl, (route) => route.fulfill({ status: 401, json: { error: 'fixture upstream denied' } }))
  await page.route('**/api/providers/client?**', (route) => route.fulfill({ status: 503, json: { error: 'fixture list unavailable' } }))
  await page.goto(baseURL + '/dashboard/quota')
  await browserExpect(page.getByRole('alert')).toContainText('Không thể tải danh sách tài khoản hạn mức')
  await browserExpect(page.getByText('Chưa kết nối nhà cung cấp', { exact: true })).toHaveCount(0)
  await page.unroute('**/api/providers/client?**')
  await page.getByRole('button', { name: 'Thử lại' }).click()
  await browserExpect(page.getByRole('alert')).toContainText('Xác thực thất bại')
  await browserExpect(page.getByText('fixture upstream denied')).toBeVisible()
  expect(page.url()).toBe(baseURL + '/dashboard/quota')
  const refresh = page.locator(`[data-quota-account="${account.id}"]`)
    .getByRole('button', { name: 'Làm mới hạn mức', exact: true })
  await page.unroute(quotaUrl)
  await page.route(quotaUrl, (route) => route.fulfill({ json: { message: 'fixture provider message', quotas: {} } }))
  await refresh.click()
  await browserExpect(page.getByRole('status').filter({ hasText: 'Thông tin hạn mức từ nhà cung cấp' })).toBeVisible()
  await browserExpect(page.getByText('fixture provider message')).toBeVisible()
  await page.context().clearCookies()
  await page.unroute(quotaUrl)
  await refresh.click()
  await page.waitForURL('**/login')
  await browserExpect(page.getByLabel('Mật khẩu', { exact: true })).toBeFocused()
  await browserExpect(page.getByText(/Mật khẩu mặc định/)).toHaveCount(0)
  await page.getByLabel('Mật khẩu', { exact: true }).fill('invalid-fixture')
  await page.getByRole('button', { name: 'Đăng nhập', exact: true }).click()
  await browserExpect(page.getByRole('alert')).toContainText('Sai mật khẩu. Còn')
  await page.getByLabel('Mật khẩu', { exact: true }).fill(PASSWORD)
  await page.getByRole('button', { name: 'Đăng nhập', exact: true }).click()
  await page.waitForURL('**/dashboard/**')
}, timeout)

test('the wizard focuses both steps and explains the setup modes in Vietnamese', async () => {
  const setup = await startDashboard(0, { binary: process.env.PARITY_UI_BINARY, wizard: true, language: 'default' })
  try {
    const { page } = setup
    await page.setViewportSize({ width: 390, height: 850 })
    const password = page.getByLabel('Mật khẩu mới', { exact: true })
    await browserExpect(password).toBeFocused()
    await password.fill(PASSWORD)
    await page.getByLabel('Xác nhận mật khẩu').fill(PASSWORD)
    await page.getByRole('button', { name: 'Tiếp tục' }).click()
    const mode = page.getByRole('radio', { name: /Cá nhân/ })
    await browserExpect(mode).toBeFocused()
    await browserExpect(page.getByText(/Bước 2\/2/)).toBeVisible()
    await page.getByRole('button', { name: 'Tạo mật khẩu', exact: true }).click()
    await page.waitForURL('**/dashboard/**')
  } finally {
    await setup.stop()
  }
}, timeout)

test('Usage numbers and key dates use the chosen locale across midnight in the same time zone', async () => {
  const { page, baseURL } = app
  const session = await page.context().newCDPSession(page)
  await session.send('Emulation.setTimezoneOverride', { timezoneId: 'Asia/Ho_Chi_Minh' })
  await page.setViewportSize({ width: 390, height: 850 })
  await page.evaluate(() => localStorage.setItem('compactUnits', '0'))
  await page.route('**/api/usage/stats**', (route) => route.fulfill({
    json: {
      totalPromptTokens: 13579,
      totalCost: 1234.56,
      recentRequests: [{ model: 'fixture/model', status: 'ok', timestamp: new Date(Date.now() - 125_000).toISOString() }],
    },
  }))
  await page.goto(baseURL + '/dashboard/usage')
  await browserExpect(page.getByText('13.579', { exact: true })).toBeVisible()
  await browserExpect(page.getByText(/1\.234,56.*US\$/)).toBeVisible()
  await browserExpect(page.getByText('2 phút trước', { exact: true })).toBeVisible()
  await page.getByRole('combobox', { name: 'Ngôn ngữ' }).selectOption('en')
  await browserExpect(page.getByText('13,579', { exact: true })).toBeVisible()
  await browserExpect(page.getByText(/\$1234\.56/)).toBeVisible()
  await browserExpect(page.getByText('2m ago', { exact: true })).toBeVisible()
  await page.route('**/api/keys', (route) => route.fulfill({
    json: [{ id: 'clock-fixture', name: 'Clock fixture', createdAt: '2027-01-12T18:01:00Z', usedCount: 13579 }],
  }))
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.goto(baseURL + '/dashboard/keys')
  await browserExpect(page.getByText(/1\/13\/2027.*13,579 req/)).toBeVisible()
  await page.getByRole('combobox', { name: 'Language' }).selectOption('vi')
  await browserExpect(page.getByText(/13\/1\/2027.*13\.579 yêu cầu/)).toBeVisible()
  await page.unroute('**/api/keys')
  await page.unroute('**/api/usage/stats**')
  await session.detach()
}, timeout)

test('search translates dashboard results without changing the query or its route', async () => {
  const { page, baseURL } = app
  await page.goto(baseURL + '/dashboard/keys')
  const open = page.getByRole('button', { name: 'Mở tìm kiếm' })
  await open.click()
  const search = page.getByRole('dialog', { name: 'Tìm kiếm' })
  const query = search.getByRole('textbox', { name: 'Từ khóa tìm kiếm' })
  await browserExpect(query).toBeFocused()
  await query.fill('theo dõi hạn mức')
  await query.press('Enter')
  await browserExpect(search.getByText('Theo dõi hạn mức', { exact: true })).toBeVisible()
  await search.getByRole('combobox', { name: 'Ngôn ngữ' }).selectOption('en')
  const english = page.getByRole('dialog', { name: 'Search' })
  await browserExpect(english.getByRole('textbox', { name: 'Search query' })).toHaveValue('theo dõi hạn mức')
  await browserExpect(english.getByText('Quota Tracker', { exact: true })).toBeVisible()
  await english.getByRole('combobox', { name: 'Language' }).selectOption('vi')
  await query.fill('fixture-missing-Z')
  await query.press('Enter')
  await browserExpect(search.getByText(/Không tìm thấy “fixture-missing-Z”/)).toBeVisible()
  await page.keyboard.press('Escape')
  await browserExpect(open).toBeFocused()
}, timeout)

test('Provider localizes counts and model controls without changing its route or sort value', async () => {
  const { page, baseURL } = app
  const provider = baseURL + '/dashboard/providers/deepseek'
  await page.goto(provider)
  await browserExpect(page.getByText('0 kết nối', { exact: true })).toBeVisible()
  await browserExpect(page.getByRole('heading', { name: 'Kết nối', exact: true })).toBeVisible()
  await browserExpect(page.getByRole('button', { name: /Kiểm tra từng kết nối$/ })).toBeVisible()
  await browserExpect(page.getByRole('button', { name: 'Header tùy chỉnh', exact: true })).toBeVisible()
  const viSort = page.getByRole('combobox', { name: 'Sắp xếp mô hình', exact: true })
  await browserExpect(viSort.locator('option:checked')).toHaveText('Thứ tự danh mục')
  await viSort.selectOption('az')
  await page.getByRole('combobox', { name: 'Ngôn ngữ' }).selectOption('en')
  await browserExpect(page.getByText('0 connections', { exact: true })).toBeVisible()
  await browserExpect(page.getByRole('combobox', { name: 'Sort models', exact: true })).toHaveValue('az')
  expect(page.url()).toBe(provider)
  await page.getByRole('combobox', { name: 'Language' }).selectOption('vi')
}, timeout)
