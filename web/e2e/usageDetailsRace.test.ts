import { afterAll, beforeAll, test } from 'bun:test'
import { expect } from '@playwright/test'
import { startDashboard, type Dashboard } from './harness'

const timeout = 60_000
let app: Dashboard

beforeAll(async () => {
  app = await startDashboard(0, { binary: process.env.PARITY_UI_BINARY, language: 'default' })
}, timeout)

afterAll(async () => {
  await app?.stop()
}, timeout)

test('Usage Details ignores late 200 and 503 responses from earlier periods and pages', async () => {
  const { page, baseURL } = app
  const today = Promise.withResolvers<void>()
  const releaseToday = Promise.withResolvers<void>()
  const secondPage = Promise.withResolvers<void>()
  const releaseSecondPage = Promise.withResolvers<void>()
  const month = Promise.withResolvers<void>()
  const releaseMonth = Promise.withResolvers<void>()
  let monthReads = 0
  const endpoint = '**/api/usage/request-details?**'
  const rows = (model: string, total: number) => ({
    details: [{ id: model, model, provider: 'fixture', status: 'success' }],
    total,
  })
  await page.route(endpoint, async (route) => {
    const query = new URL(route.request().url()).searchParams
    const period = query.get('period')
    if (period === 'today') {
      today.resolve()
      await releaseToday.promise
      return route.fulfill({ json: rows('fixture-old-today', 88) })
    }
    if (period === '7d' && query.get('offset') === '20') {
      secondPage.resolve()
      await releaseSecondPage.promise
      return route.fulfill({ status: 503, json: { error: 'fixture-old-page-503' } })
    }
    if (period === '7d') return route.fulfill({ json: rows('fixture-new-week', 41) })
    if (period === '30d' && ++monthReads === 1) {
      month.resolve()
      await releaseMonth.promise
      const offset = query.get('offset')
      return route.fulfill({ json: rows('fixture-new-month-offset-' + offset, 17) })
    }
    return route.fulfill({ status: 503, json: { error: 'fixture-current-detail' } })
  })

  async function settleResponse(period: string, release: () => void) {
    const delivered = page.waitForResponse((response) =>
      new URL(response.url()).pathname === '/api/usage/request-details' &&
      new URL(response.url()).searchParams.get('period') === period)
    release()
    await (await delivered).finished()
    await page.evaluate(() => new Promise<void>((resolve) =>
      requestAnimationFrame(() => requestAnimationFrame(() => resolve()))))
  }

  try {
    await page.goto(baseURL + '/dashboard/usage')
    await page.getByRole('button', { name: /Tổng quan/ }).click()
    await page.getByRole('option', { name: 'Chi tiết' }).click()
    await today.promise
    await page.getByRole('button', { name: 'Hôm nay', exact: true }).click()
    await page.getByRole('option', { name: '7 ngày qua' }).click()
    await expect(page.getByText('fixture-new-week', { exact: true })).toBeVisible()
    await settleResponse('today', releaseToday.resolve)
    await expect(page.getByText('fixture-new-week', { exact: true })).toBeVisible()
    await expect(page.getByText('fixture-old-today', { exact: true })).toHaveCount(0)

    await page.getByRole('button', { name: 'Tiếp theo' }).click()
    await secondPage.promise
    await expect(page.getByRole('status').filter({ hasText: 'Đang tải lịch sử yêu cầu' })).toBeVisible()
    await page.getByRole('button', { name: '7 ngày qua', exact: true }).click()
    await page.getByRole('option', { name: '30 ngày qua' }).click()
    await month.promise
    await expect(page.getByRole('status').filter({ hasText: 'Đang tải lịch sử yêu cầu' })).toBeVisible()
    releaseMonth.resolve()
    await expect(page.getByText('fixture-new-month-offset-0', { exact: true })).toBeVisible()
    await settleResponse('7d', releaseSecondPage.resolve)
    await expect(page.getByText('fixture-new-month-offset-0', { exact: true })).toBeVisible()
    await expect(page.getByRole('alert')).toHaveCount(0)

    await page.getByRole('button', { name: 'Làm mới', exact: true }).click()
    const alert = page.getByRole('alert')
    await expect(alert).toContainText('Không thể tải lịch sử yêu cầu')
    await expect(alert).toContainText('fixture-current-detail')
    await page.getByRole('combobox', { name: 'Ngôn ngữ' }).selectOption('en')
    await expect(page.getByRole('textbox', { name: 'Filter model, account, provider...' })).toBeVisible()
    await expect(alert).toContainText('Failed to load request history')
    await expect(alert).toContainText('fixture-current-detail')
  } finally {
    releaseToday.resolve()
    releaseSecondPage.resolve()
    releaseMonth.resolve()
    await page.unroute(endpoint)
  }
}, timeout)
