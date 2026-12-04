#!/usr/bin/env node
// Screenshots of the badge app for the docs, taken from the live demo (the real app on the badge
// simulator, with the badge's own fonts). Run through `make site-shots`, which builds the site first:
//
//   node app/site/tools/shots.cjs _site app/site/img/docs
//
// It serves SITE_DIR on a free loopback port while it works.
// Needs playwright-core (NODE_PATH, e.g. `npm i -g playwright-core`) and a Chromium: set CHROMIUM
// to its path if Playwright has none of its own. Each screen is saved at twice the badge's 320x240,
// pixel for pixel, as <name>-light.png and an identical <name>-dark.png (the docs switch by theme).
const { chromium } = require('playwright-core')
const fs = require('fs')
const http = require('http')
const path = require('path')

const [siteDir, outDir] = process.argv.slice(2)
if (!siteDir || !outDir) {
  console.error('usage: shots.cjs SITE_DIR OUT_DIR')
  process.exit(2)
}

const TYPES = { '.html': 'text/html', '.js': 'text/javascript', '.mjs': 'text/javascript', '.css': 'text/css',
  '.wasm': 'application/wasm', '.json': 'application/json', '.svg': 'image/svg+xml', '.png': 'image/png' }

function serve(root) {
  root = path.resolve(root)
  const server = http.createServer((req, res) => {
    const rel = decodeURIComponent(new URL(req.url, 'http://x').pathname)
    let file = path.join(root, rel)
    if (!file.startsWith(root)) { res.writeHead(403); return res.end() }
    if (fs.existsSync(file) && fs.statSync(file).isDirectory()) file = path.join(file, 'index.html')
    fs.readFile(file, (err, data) => {
      if (err) { res.writeHead(404); return res.end() }
      res.writeHead(200, { 'Content-Type': TYPES[path.extname(file)] || 'application/octet-stream' })
      res.end(data)
    })
  })
  return new Promise(ok => server.listen(0, '127.0.0.1', () => ok(server)))
}

async function main() {
  const server = await serve(siteDir)
  const url = `http://127.0.0.1:${server.address().port}/try/index.html`
  const browser = await chromium.launch(process.env.CHROMIUM ? { executablePath: process.env.CHROMIUM } : {})
  const page = await browser.newPage({ viewport: { width: 1200, height: 1400 } })
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  await page.goto(url)
  await page.waitForFunction(() => /Running/.test(document.getElementById('status').textContent), null, { timeout: 30000 })
  await page.focus('#badge')

  const wait = ms => page.waitForTimeout(ms)
  const press = async (key, after = 700) => { await page.keyboard.press(key, { delay: 120 }); await wait(after) }
  const save = async name => {
    const data = await page.evaluate(() => {
      const src = document.getElementById('screen')
      const c = document.createElement('canvas')
      c.width = src.width * 2
      c.height = src.height * 2
      const g = c.getContext('2d')
      g.imageSmoothingEnabled = false
      g.drawImage(src, 0, 0, c.width, c.height)
      return c.toDataURL('image/png').split(',')[1]
    })
    const buf = Buffer.from(data, 'base64')
    for (const theme of ['light', 'dark']) fs.writeFileSync(path.join(outDir, `${name}-${theme}.png`), buf)
    console.log('saved', name)
  }

  fs.mkdirSync(outDir, { recursive: true })
  // The demo's story: claude asks 5 s after the badge connects. Toasts last 1.8 s; wait them out.
  const SETTLE = 2600
  await wait(9500)
  await save('badge-question')
  // Now: wait for rex-deploy to finish (14 s) so the order settles, then move to the pull request,
  // the second row while claude waits. Selection wraps and follows the item, so look rather than count.
  await press('ArrowRight', 7000)
  const rowLit = y => page.evaluate(y => {
    const d = document.getElementById('screen').getContext('2d').getImageData(150, y, 1, 1).data
    return d[0] + d[1] + d[2]
  }, y)
  for (let i = 0; i < 6; i++) {
    const [pr, other] = [await rowLit(136), await rowLit(206)]
    if (pr > other + 6) break
    await press('ArrowDown', 500)
  }
  await wait(SETTLE)
  await save('badge-now')
  await press('Enter', SETTLE)
  await save('badge-detail')
  await press('ArrowLeft', 900)
  await press('ArrowLeft', 900)
  await press('Enter', 450)
  await save('badge-sent')
  await browser.close()
  server.close()
  if (errors.length) {
    console.error(errors.join('\n'))
    process.exit(1)
  }
}

main().catch(e => { console.error(e); process.exit(1) })
