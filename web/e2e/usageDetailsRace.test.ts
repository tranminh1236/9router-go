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
    await page.getByRole('combobox', { name: 'Language' }).selectOption('vi')
  } finally {
    releaseToday.resolve()
    releaseSecondPage.resolve()
    releaseMonth.resolve()
    await page.unroute(endpoint)
  }
}, timeout)

test('Usage Details can retry or leave a failed page in the current period', async () => {
  const { page, baseURL } = app
  const endpoint = '**/api/usage/request-details?**'
  const details = Array.from({ length: 61 }, (_, index) => ({
    id: String(index + 1), model: `fixture-row-${index + 1}`, provider: 'fixture', status: 'success',
  }))
  const reads: string[] = []
  let failSecondPage = true
  await page.route(endpoint, async (route) => {
    const query = new URL(route.request().url()).searchParams
    const offset = Number(query.get('offset'))
    const limit = Number(query.get('limit'))
    reads.push(`${query.get('period')}:${offset}:${limit}`)
    if (offset === 20 && failSecondPage) {
      return route.fulfill({ status: 503, json: { error: 'fixture page two unavailable' } })
    }
    return route.fulfill({ json: { details: details.slice(offset, offset + limit), total: details.length } })
  })

  try {
    await page.goto(baseURL + '/dashboard/usage')
    await page.getByRole('button', { name: /Tổng quan/ }).click()
    await page.getByRole('option', { name: 'Chi tiết' }).click()
    await expect(page.getByText('Đang hiện 20/61 yêu cầu (trang 1)')).toBeVisible()
    await expect(page.getByText('fixture-row-1', { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Tiếp theo' }).click()

    const alert = page.getByRole('alert')
    const retry = page.getByRole('button', { name: 'Thử lại', exact: true })
    const back = page.getByRole('button', { name: 'Trang trước', exact: true })
    await expect(alert).toContainText('Không thể tải lịch sử yêu cầu cho kỳ Hôm nay, trang 2.')
    await expect(alert).toContainText('fixture page two unavailable')
    for (let attempt = 2; attempt <= 3; attempt++) {
      await retry.click()
      await expect.poll(() => reads.filter((read) => read === 'today:20:20').length).toBe(attempt)
      await expect(alert).toContainText('Hôm nay, trang 2')
      await expect(back).toBeEnabled()
    }
    await page.getByRole('combobox', { name: 'Ngôn ngữ' }).selectOption('en')
    await expect(alert).toContainText('Failed to load request history for Today, page 2.')
    await expect(alert).toContainText('fixture page two unavailable')
    await page.getByRole('button', { name: 'Previous page', exact: true }).click()
    await expect(page.getByText('Showing 20 of 61 requests (Page 1)')).toBeVisible()
    await expect(page.getByText('fixture-row-1', { exact: true })).toBeVisible()
    await expect(alert).toHaveCount(0)

    await page.getByRole('button', { name: 'Next', exact: true }).click()
    await expect(alert).toContainText('Today, page 2')
    failSecondPage = false
    await page.getByRole('button', { name: 'Retry', exact: true }).click()
    await expect(page.getByText('Showing 20 of 61 requests (Page 2)')).toBeVisible()
    await expect(page.getByText('fixture-row-21', { exact: true })).toBeVisible()
    await expect(alert).toHaveCount(0)
    await page.getByRole('button', { name: 'Previous', exact: true }).click()
    await expect(page.getByText('Showing 20 of 61 requests (Page 1)')).toBeVisible()
    await expect(page.getByRole('button', { name: 'Today', exact: true })).toBeVisible()
    expect(reads).toEqual(['today:0:20', 'today:20:20', 'today:20:20', 'today:20:20', 'today:0:20', 'today:20:20', 'today:20:20', 'today:0:20'])
  } finally {
    await page.unroute(endpoint)
  }
}, timeout)
