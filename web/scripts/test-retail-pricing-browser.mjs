import assert from 'node:assert/strict'
import { createRequire } from 'node:module'

const require = createRequire(import.meta.url)
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright')
const base = process.env.RETAIL_TEST_URL || 'http://127.0.0.1:4317'
const browser = await chromium.launch({
  executablePath: process.env.CHROMIUM_PATH,
  headless: true,
  args: ['--no-sandbox'],
})
const page = await browser.newPage()
const errors = []
page.on('pageerror', (error) => errors.push(error.message))
page.on('console', (message) => {
  if (message.type() === 'error') console.error(message.text())
})
const previews = []
const publications = []
let active = null
let historyReads = 0
let monitorReads = 0
let editorReads = 0
let role = 100
const model = {
  modelId: 'claude-opus-5-5',
  multiplier: '',
  referenceCurrency: 'USD',
  referenceSource: 'Fixture verified reference',
  referenceObservedAt: '2026-11-11',
  referenceVerified: true,
  referencePrices: { inputPricePerMillion: 5, outputPricePerMillion: 25 },
}
const hiddenModel = {
  ...model,
  modelId: 'hidden-fixture',
  multiplier: '0.3',
  visibleToUsers: false,
}
await page.route('**/api/**', async (route) => {
  const url = new URL(route.request().url())
  if (url.pathname === '/api/log/acu-channel-monitor') monitorReads++
  let data = {}
  if (url.pathname === '/api/user/auth/refresh') {
    const now = Math.floor(Date.now() / 1000)
    data = {
      access_token: 'fixture-not-a-production-token',
      token_type: 'Bearer',
      access_expires_at: now + 3600,
      user: { id: 1, username: 'fixture', role, status: 1 },
      session: {
        sid: 'fixture-session',
        current: true,
        login_method: 'password',
        ip: '127.0.0.1',
        user_agent: 'fixture',
        created_at: now,
        last_active_at: now,
        expires_at: now + 3600,
      },
    }
  } else if (url.pathname === '/api/option/acu-retail-pricing') {
    if (route.request().method() === 'POST') {
      const input = route.request().postDataJSON()
      if (input.publish) {
        publications.push(input)
        active = input.book
        data = { status: 'effective', effectiveAt: active.effectiveAt }
      } else {
        previews.push(input.book)
        data = { status: 'preview', book: input.book }
      }
    } else if (url.searchParams.get('view') === 'paid') {
      if (++historyReads === 1) {
        return route.fulfill({
          json: { success: false, message: 'statement timeout' },
        })
      }
      data = { rows: [] }
    } else {
      editorReads++
      data = {
        active,
        initialModels: [model, hiddenModel],
        versions: publications.map(({ book }) => ({
          version: book.version,
          effective_at: book.effectiveAt,
        })),
      }
    }
  } else if (url.pathname === '/api/option/acu-retail-media-economics') {
    data = {
      rows: [
        {
          modelId: 'fixture-media',
          calls: 1,
          revenueCny: '5.87',
          costCny: '5.87',
        },
      ],
    }
  } else if (url.pathname === '/api/option/acu-retail-profile-ranks') {
    data = { profiles: [] }
  } else if (url.pathname === '/api/pricing') {
    data = []
  } else if (['/api/option/', '/api/option'].includes(url.pathname)) data = []
  else if (url.pathname === '/api/notice') data = ''
  else if (url.pathname === '/api/setup') data = { status: true }
  else if (url.pathname === '/api/status') {
    data = {
      setup: true,
      system_name: 'ACUindex',
      quota_per_unit: 500000,
      usd_exchange_rate: 6.74,
      quota_display_type: 'CNY',
    }
  }
  await route.fulfill({ json: { success: true, message: '', data } })
})
await page.addInitScript(() => {
  localStorage.setItem('setup_status_checked', 'true')
  localStorage.setItem('i18nextLng', 'en')
})
try {
  await page.goto(`${base}/system-settings/billing/acu-model-pricing`)
  await page.waitForURL(
    '**/usage-logs/channel-monitor?monitorTab=retail-pricing'
  )
  assert.equal(
    await page
      .getByRole('tab', { name: 'ACU Model Multipliers' })
      .getAttribute('aria-selected'),
    'true'
  )
  await page.getByRole('tab', { name: 'Supplier balances' }).waitFor()
  await page.getByRole('heading', { name: 'ACU Model Multipliers' }).waitFor()
  const warning = page
    .getByRole('alert')
    .filter({ hasText: 'Some cost or ranking data is unavailable' })
  await warning.waitFor()
  await page.getByRole('rowheader', { name: 'fixture-media' }).waitFor()
  assert.equal(await page.locator('dl dd').nth(1).innerText(), '—')
  await warning.getByRole('button', { name: 'Retry' }).click()
  await warning.waitFor({ state: 'hidden' })
  assert.equal(await page.locator('dl dd').nth(1).innerText(), '¥5.87')
  assert.equal(monitorReads, 0)
  await page.reload()
  await page.getByRole('heading', { name: 'ACU Model Multipliers' }).waitFor()
  await page.getByRole('tab', { name: 'Supplier balances' }).click()
  await page.waitForURL('**/usage-logs/channel-monitor?monitorTab=suppliers')
  await page.goBack()
  await page.getByRole('heading', { name: 'ACU Model Multipliers' }).waitFor()
  await page.getByRole('button', { name: 'Create price draft' }).click()
  await page
    .getByRole('textbox', {
      name: `${model.modelId} Fixed settlement multiplier`,
    })
    .fill('0.15')
  const visibility = page.getByRole('switch', {
    name: `${model.modelId} Show to users`,
  })
  const hiddenVisibility = page.getByRole('switch', {
    name: `${hiddenModel.modelId} Show to users`,
  })
  assert.equal(await visibility.getAttribute('aria-checked'), 'true')
  assert.equal(await hiddenVisibility.getAttribute('aria-checked'), 'false')
  await page.getByLabel('Change reason').fill('fixture review')
  const publish = page.getByRole('button', { name: 'Publish immediately' })
  const preview = page.getByRole('button', { name: 'Preview', exact: true })
  const confirm = page.getByRole('checkbox', {
    name: 'Confirm model multipliers, reference prices, and visibility',
  })
  assert.equal(await publish.isDisabled(), true)
  await preview.click()
  await confirm.check()
  assert.equal(await publish.isEnabled(), true)
  await visibility.press('Space')
  assert.equal(await visibility.getAttribute('aria-checked'), 'false')
  assert.equal(await hiddenVisibility.getAttribute('aria-checked'), 'false')
  await hiddenVisibility.click()
  assert.equal(await hiddenVisibility.getAttribute('aria-checked'), 'true')
  assert.equal(await publish.isDisabled(), true)
  assert.equal(publications.length, 0)

  await page.getByText('Reference price snapshot', { exact: true }).click()
  await page.getByRole('button', { name: 'Apply reference snapshot' }).click()
  assert.equal(await visibility.getAttribute('aria-checked'), 'false')
  assert.equal(await hiddenVisibility.getAttribute('aria-checked'), 'true')
  await preview.click()
  await confirm.check()
  assert.equal(previews.length, 2)
  assert.equal(previews[0].models[0].visibleToUsers, undefined)
  assert.equal(previews[0].models[1].visibleToUsers, false)
  assert.equal(previews[1].models[0].visibleToUsers, false)
  assert.equal(previews[1].models[1].visibleToUsers, true)
  await publish.click()
  await page.getByText('Price book is effective', { exact: false }).waitFor()
  assert.equal(publications.length, 1)
  assert.deepEqual(publications[0].book.models, previews[1].models)
  await page.reload()
  await page
    .getByRole('row', { name: /claude-opus-5-5/ })
    .getByText('Hidden from users')
    .waitFor()
  await page
    .getByRole('row', { name: /hidden-fixture/ })
    .getByText('Shown to users')
    .waitFor()
  assert.equal(await page.getByRole('switch').count(), 0)
  for (const [name, width, height] of [
    ['desktop', 1440, 1000],
    ['mobile', 390, 844],
  ]) {
    await page.setViewportSize({ width, height })
    await page.screenshot({
      path: `/tmp/acu-retail-pricing-${name}.png`,
      fullPage: true,
    })
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth > innerWidth
    )
    assert.equal(overflow, false, `${name} page must not overflow horizontally`)
  }
  assert.deepEqual(errors, [])
  role = 10
  const beforeForbidden = editorReads
  await page.reload()
  await page.waitForURL('**/403')
  assert.equal(editorReads, beforeForbidden)
  console.log(
    'Retail pricing UI: visibility defaults, draft, snapshot, preview, publication, desktop/mobile passed'
  )
} catch (error) {
  console.error(errors)
  console.error(await page.locator('body').innerText())
  await page.screenshot({
    path: '/tmp/acu-retail-pricing-failure.png',
    fullPage: true,
  })
  throw error
} finally {
  await browser.close()
}
