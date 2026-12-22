// Run with Playwright against a local XDrop instance. Never contacts X.
const { chromium } = require('playwright')
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const base = process.env.XDROP_BASE || 'http://127.0.0.1:8080'

async function test(browser) {
  const context = await browser.newContext({ viewport: { width: 1920, height: 946 } })
  const page = await context.newPage()
  page.setDefaultTimeout(8000)
  const cdn = [], proxy = new Set(), lookups = []
  await context.route('**/api/posts/*', route => {
    const id = route.request().url().split('/').at(-1)
    lookups.push(id)
    const src = 'https://video.twimg.com/ext_tw_video/' + id + '/vid/1280x720/test.mp4'
    const options = [{ key: id + '/1/720', quality: 720, extension: 'mp4', src }]
    return route.fulfill({ json: { id, media: [{ type: 'video', options }] } })
  })
  await context.route('https://video.twimg.com/**', route => {
    const id = new URL(route.request().url()).pathname.split('/')[2]
    cdn.push(id)
    if (id.endsWith('2')) return route.abort('failed')
    return route.fulfill({ contentType: 'video/mp4', headers: { 'Access-Control-Allow-Origin': '*' }, body: 'from CDN' })
  })
  await context.route('**/download/**', route => {
    const url = new URL(route.request().url())
    proxy.add(url.searchParams.get('transfer'))
    return route.fulfill({ headers: { 'Content-Disposition': 'attachment; filename=proxy.mp4' }, body: 'from Go' })
  })
  await context.route('**/api/transfers/*', route => {
    const id = route.request().url().split('/').at(-1)
    return route.fulfill({ body: proxy.has(id) ? 'sent' : 'missing' })
  })
  await page.goto(base)
  await page.waitForFunction(() => navigator.serviceWorker.controller !== null)
  await page.evaluate(() => document.fonts.ready)
  const links = Array.from({length:5}, (_,i) => 'https://x.com/longusername123/status/213233873745968742' + (i + 1))
  const field = page.locator('#links')
  const paste = text => field.evaluate((el, text) => {
    const clipboardData = new DataTransfer()
    clipboardData.setData('text/plain', text)
    el.dispatchEvent(new ClipboardEvent('paste', { bubbles: true, clipboardData }))
  }, text)
  await Promise.all([page.waitForResponse('**/api/posts/*'), paste(links[0])])
  assert.equal(lookups.length, 1)
  assert(await field.evaluate(el => el.scrollWidth <= el.clientWidth && el.clientHeight === 24))
  await page.click('#submit')
  const save = async () => {
    const [file] = await Promise.all([page.waitForEvent('download'), page.click('.save')])
    await page.waitForSelector('.save:enabled')
    return fs.readFile(await file.path(), 'utf8')
  }
  assert.equal(await save(), 'from CDN')
  assert.equal(proxy.size, 0)
  assert.equal(lookups.length, 1)
  await paste(links[1])
  await page.click('#submit')
  assert.equal(await save(), 'from Go')
  assert.equal(proxy.size, 1)
  assert.equal(cdn.length, 2)
  console.log('PASS single metadata request, direct CDN and fallback after connection failure')
  await paste(links.join('\n'))
  for (const width of [1920, 1366, 768, 390, 320, 1920]) {
    await page.setViewportSize({ width, height: 844 })
    await page.waitForFunction(() => {
      const el = document.querySelector('#links')
      return el.clientHeight >= el.scrollHeight && el.clientWidth >= el.scrollWidth && !el.scrollTop
    })
    assert.equal(await field.inputValue(), links.join('\n'))
  }
  console.log('PASS no horizontal or vertical clipping for five links after resizing')
}

chromium.launch({ ignoreDefaultArgs: ['--hide-scrollbars'] }).then(async browser => {
  try { await test(browser) } finally { await browser.close() }
}).catch(error => {
  console.error(error)
  process.exitCode = 1
})
