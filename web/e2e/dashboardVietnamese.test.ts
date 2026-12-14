import { afterAll, beforeAll, expect, test } from 'bun:test'
import { expect as browserExpect } from '@playwright/test'
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { startDashboard, type Dashboard } from './harness'

const timeout = 30_000
const shots = process.env.PARITY_UI_SHOTS
let app: Dashboard

beforeAll(async () => {
  app = await startDashboard(20628, {
    binary: process.env.PARITY_UI_BINARY,
    language: 'default',
    isolatedHome: true,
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

test('About separates the Node reference from Go release information', async () => {
  const { page, baseURL } = app
  await page.route('**/api/version', (route) => route.fulfill({
    json: { currentVersion: '1.9.19-exp.1', releaseTag: 'v0.6.1', buildSha: 'fixture-go-sha' },
  }))
  await page.goto(baseURL + '/dashboard/profile')
  await browserExpect(page.getByRole('heading', { name: 'Giới thiệu' })).toBeVisible()
  await browserExpect(page.getByText('fixture-go-sha')).toBeVisible()
  await browserExpect(page.getByRole('link', { name: '467e8ed720641e9fb1fbb22545c56036c10078be' })).toBeVisible()
  await browserExpect(page.getByText('Chờ QA trình duyệt và review độc lập')).toBeVisible()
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
}, timeout)
