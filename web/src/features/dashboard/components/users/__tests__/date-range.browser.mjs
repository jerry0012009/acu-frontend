import assert from 'node:assert/strict'

const { chromium } = await import(process.env.PLAYWRIGHT_MODULE || 'playwright')
const base = process.env.DASHBOARD_BASE_URL || 'http://127.0.0.1:5197'
const browser = await chromium.launch()

try {
  for (const width of [390, 1440]) {
    const context = await browser.newContext({
      viewport: { width, height: 900 },
      locale: 'en-US',
      timezoneId: 'Asia/Shanghai',
    })
    const user = { id: 42, username: 'fixture', role: 10, setting: '{}' }
    const requests = []
    await context.route('**/api/**', async (route) => {
      const url = new URL(route.request().url())
      let data = ''
      switch (url.pathname) {
        case '/api/setup':
          data = { status: true, root_init: true }
          break
        case '/api/status':
          data = { setup: true, system_name: 'ACU', quota_per_unit: 500000 }
          break
        case '/api/user/self':
          data = user
          break
        case '/api/user/auth/refresh':
          data = {
            access_token: 'fixture',
            token_type: 'Bearer',
            access_expires_at: 9999999999,
            user,
            session: {
              sid: 'fixture',
              current: true,
              login_method: 'test',
              ip: '',
              user_agent: '',
              created_at: 1,
              last_active_at: 1,
              expires_at: 9999999999,
            },
          }
          break
        case '/api/data/users':
          requests.push(url.searchParams)
          data = []
          break
        default:
          break
      }
      await route.fulfill({ json: { success: true, data } })
    })
    const page = await context.newPage()
    const errors = []
    page.on('pageerror', (error) => errors.push(error.message))
    page.on('console', (message) => {
      if (message.type() === 'error') errors.push(message.text())
    })
    const endpoint = (response) =>
      new URL(response.url()).pathname === '/api/data/users'
    await Promise.all([
      page
        .waitForResponse(endpoint, { timeout: 12000 })
        .catch(async (error) => {
          throw new Error(
            `${page.url()}: ${await page.locator('body').innerText()} ${errors.join('; ')}`,
            { cause: error }
          )
        }),
      page.goto(`${base}/dashboard/users`),
    ])
    await page.getByRole('button', { name: 'Date Range', exact: true }).click()
    const start = page.getByLabel('Start date', { exact: true })
    const end = page.getByLabel('End date', { exact: true })
    const confirm = page.getByRole('button', { name: 'Confirm', exact: true })
    assert.equal(await confirm.isDisabled(), true)
    await start.fill('2026-11-30')
    await end.fill('2026-11-29')
    await page.getByText('End date cannot be before start date.').waitFor()
    assert.equal(await confirm.isDisabled(), true)
    await end.fill('2026-11-30')
    assert.equal(requests.length, 1, 'draft changes must not query')
    for (const input of [start, end]) {
      const box = await input.boundingBox()
      assert.ok(
        box && box.width >= 140 && box.x >= 0 && box.x + box.width <= width
      )
    }
    await Promise.all([page.waitForResponse(endpoint), confirm.click()])
    assert.equal(requests.length, 2)
    assert.equal(requests[1].get('start_timestamp'), '1795968000')
    assert.equal(requests[1].get('end_timestamp'), '1796054399')
    await page
      .getByRole('button', { name: '2026-11-30 ~ 2026-11-30' })
      .waitFor()
    await Promise.all([
      page.waitForResponse(endpoint),
      page.getByRole('tab', { name: '7 Days', exact: true }).click(),
    ])
    await page
      .getByRole('button', { name: 'Date Range', exact: true })
      .waitFor()
    assert.deepEqual(errors, [])
    await context.close()
  }
} finally {
  await browser.close()
}
