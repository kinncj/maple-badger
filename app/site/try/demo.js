// Runs the real Maple Badger badge app in the browser: the badge simulator
// (MicroPython in WebAssembly with the badge firmware API, from
// badger/badger.github.io, MIT) plus demo_companion.py, a pretend companion
// that speaks the badge wire protocol. The app file is the one `maple-badger
// badge install` puts on a badge, unchanged.

const ROOT = '/system/apps/maple_badger'
// The simulator's touch-pad bits (editor_support.py), which the firmware's
// button groups read the same as the physical buttons.
const PAD = { left: 256, right: 512, select: 1024, up: 2048, down: 4096 }
const KEYS = {
  ArrowLeft: 'left', ArrowRight: 'right', ArrowUp: 'up', ArrowDown: 'down',
  Enter: 'select', ' ': 'select', a: 'left', d: 'right', w: 'up', s: 'down',
}

const $ = id => document.getElementById(id)
const screen = $('screen')
const ctx = screen.getContext('2d')
const status = $('status')
const lights = [...document.querySelectorAll('.led')]
const held = new Set()
const since = {}
// The app reads buttons once a frame; a tap shorter than that would be missed.
const MIN_PRESS_MS = 90
let worker = null
let program = null
let started = false

function say(text, busy = false) {
  status.textContent = text
  status.classList.toggle('busy', busy)
}

async function text(path) {
  const r = await fetch(path)
  if (!r.ok) throw new Error(`${path}: HTTP ${r.status}`)
  return r.text()
}

// The same launch the badge editor uses (badge-editor-project.ts): editor
// support, firmware compatibility, then the app as /system/apps/<name>.
async function buildProgram() {
  const [compat, demo, app] = await Promise.all([
    text('firmware_compat.py'), text('demo_companion.py'), text('app/__init__.py'),
  ])
  const path = `${ROOT}/__init__.py`
  const code = `import editor_support
import os, sys
os.chdir(${JSON.stringify(ROOT)})
sys.path[:0] = [${JSON.stringify(ROOT)}, "/system/lib", "/lib", "/system"]
${compat}
${demo}
__file__ = ${JSON.stringify(path)}
exec(compile(${JSON.stringify(app)}, __file__, 'exec'))`
  return { program: code, files: [{ name: path, content: new TextEncoder().encode(app) }] }
}

function send(msg) {
  if (worker) worker.postMessage(msg)
}

function pushButtons() {
  let mask = 0
  for (const b of held) mask |= PAD[b]
  send({ buttons: mask })
}

function press(button, down) {
  if (down) {
    held.add(button)
    since[button] = performance.now()
  } else {
    const left = MIN_PRESS_MS - (performance.now() - (since[button] || 0))
    if (left > 0) {
      setTimeout(() => press(button, false), left)
      return
    }
    held.delete(button)
  }
  document.querySelectorAll(`[data-button="${button}"]`).forEach(el => el.classList.toggle('held', down))
  pushButtons()
}

function onMessage({ data }) {
  if (data.ready) {
    send(program)
    return
  }
  if (data.frame) {
    const { buffer, width, height } = data.frame
    if (screen.width !== width) { screen.width = width; screen.height = height }
    ctx.putImageData(new ImageData(new Uint8ClampedArray(buffer), width, height), 0, 0)
    if (!started) { started = true; say('Running. Use the buttons or your arrow keys and Enter.') }
    return
  }
  if (data.caselights) {
    data.caselights.forEach((v, i) => lights[i] && lights[i].style.setProperty('--on', v.toFixed(2)))
    return
  }
  if (data.backlight !== undefined) {
    screen.style.filter = `brightness(${0.35 + 0.65 * Math.max(0, Math.min(1, data.backlight))})`
    return
  }
  if (data.bootError) {
    say(`The simulator could not start in this browser: ${data.bootError}`)
    return
  }
  if (data.failed) say('The badge app stopped with an error. Restart to try again.')
}

async function start() {
  if (worker) worker.terminate()
  started = false
  say('Starting MicroPython…', true)
  try {
    program = program || await buildProgram()
  } catch (e) {
    say(`Could not load the demo: ${e.message}`)
    return
  }
  worker = new Worker('simulator/micropython.worker.js', { type: 'module' })
  worker.onmessage = onMessage
  worker.onerror = e => say(`The simulator could not start: ${e.message || 'worker error'}`)
}

document.querySelectorAll('[data-button]').forEach(el => {
  const b = el.dataset.button
  el.addEventListener('pointerdown', e => { e.preventDefault(); el.setPointerCapture(e.pointerId); press(b, true) })
  const up = () => held.has(b) && press(b, false)
  el.addEventListener('pointerup', up)
  el.addEventListener('pointercancel', up)
  el.addEventListener('lostpointercapture', up)
})

const badgeEl = $('badge')
const embedded = document.documentElement.classList.contains('embed')
function keyHandler(down) {
  return e => {
    const b = KEYS[e.key]
    if (!b || e.altKey || e.ctrlKey || e.metaKey) return
    // Only while the badge (or the page, when embedded) has focus, so arrow keys still scroll elsewhere.
    if (!embedded && !badgeEl.contains(document.activeElement)) return
    e.preventDefault()
    if (down !== held.has(b)) press(b, down)
  }
}
document.addEventListener('keydown', keyHandler(true))
document.addEventListener('keyup', keyHandler(false))
window.addEventListener('blur', () => { for (const b of [...held]) press(b, false) })
document.addEventListener('visibilitychange', () => send({ pause: document.hidden }))

$('restart').addEventListener('click', () => { start(); badgeEl.focus() })

if (!('WebAssembly' in window) || !('Worker' in window)) {
  say('This browser cannot run the simulator (it needs WebAssembly and module workers).')
} else {
  start()
}
