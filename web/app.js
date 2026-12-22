import { parseLinks, parseShortLinks, choose, clipboardText } from './links.mjs'
import { readPost, preparePosts, resolveShortLink } from './network.mjs'
import { sendFile } from './download.mjs'

const $ = id => document.getElementById(id)
const field = $('links'), quick = $('quick'), quality = $('quality')
const message = $('message'), hint = message.querySelector('span')
const baseHint = hint.textContent
let batch

function node(tag, className, text) {
  const el = document.createElement(tag)
  if (className) el.className = className
  if (text) el.textContent = text
  return el
}

function notice(text = baseHint, error = false) {
  hint.textContent = text
  message.classList.toggle('error', error)
  message.querySelector('svg').classList.toggle('hide', text !== baseHint)
}

function save(key, value) {
  try { localStorage.setItem(key, value) } catch {}
}
try {
  quick.checked = localStorage.getItem('quick') === 'true'
  quality.value = localStorage.getItem('quality') || 'default'
  if (!quality.value) quality.value = 'default'
} catch {}

function updateTheme() {
  const dark = document.documentElement.classList.contains('dark')
  $('theme').querySelector('use').setAttribute('href', dark ? '#sun' : '#moon')
  $('theme').ariaLabel = $('theme').title = dark ? 'Chế độ sáng' : 'Chế độ tối'
  document.querySelector('meta[name="theme-color"]').content = dark ? '#101d3a' : '#c7e6ff'
}
updateTheme()
$('theme').onclick = () => {
  save('theme', document.documentElement.classList.toggle('dark') ? 'dark' : 'light')
  updateTheme()
}
$('guide').onclick = () => $('instructions').showModal()
$('dismiss').onclick = () => $('instructions').close()
$('instructions').onclick = e => {
  if (e.target === $('instructions')) {
    const r = e.target.getBoundingClientRect()
    if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) e.target.close()
  }
}
function setPreference() {
  $('preference').textContent = quality.selectedOptions[0].text
  for (const file of batch?.files || []) {
    file.select.value = choose(file.options, quality.value).key
    file.select.onchange()
  }
}
setPreference()
quality.onchange = () => {
  save('quality', quality.value)
  setPreference()
}
quick.onchange = () => {
  save('quick', quick.checked)
  if (batch?.pending && !quick.checked) batch.auto = false
  notice(quick.checked ? 'Dán liên kết để tự động tải lần lượt từng tệp.' : baseHint)
}

function fitLinks() {
  field.style.height = 'auto'
  field.style.height = field.scrollHeight + 'px'
}
const autoSize = CSS.supports('field-sizing: content')
if (!autoSize) {
  let width
  new ResizeObserver(([entry]) => {
    if (width === entry.contentRect.width) return
    width = entry.contentRect.width
    fitLinks()
  }).observe(field)
  document.fonts.ready.then(fitLinks)
}
function syncField() {
  $('clear').hidden = !field.value
  if (!autoSize) fitLinks()
}
function reset() {
  resolveController?.abort()
  batch?.controller.abort()
  batch = null
  quality.disabled = false
  $('results').hidden = true
  $('submit').disabled = false
  $('list').replaceChildren()
  notice()
}
$('clear').onclick = () => {
  reset()
  field.value = ''
  syncField()
  field.focus()
}

let batch, resolveController

async function expandShortLinks(text, submit, auto) {
  const shorts = parseShortLinks(text)
  if (!shorts.length) return
  resolveController?.abort()
  resolveController = new AbortController()
  const { signal } = resolveController
  notice('Đang mở rộng liên kết t.co…')
  const resolved = await Promise.all(shorts.map(s => resolveShortLink(s.code, signal).catch(() => null)))
  if (signal.aborted) return
  const urls = resolved.filter(Boolean).map(r => r.url)
  if (!urls.length) {
    notice('Không tìm thấy liên kết bài đăng X hoặc Twitter.', true)
    return
  }
  const posts = parseLinks(urls.join('\n'))
  if (!posts.length) {
    notice('Không tìm thấy liên kết bài đăng X hoặc Twitter.', true)
    return
  }
  field.value = posts.map(p => p.url).join('\n')
  syncField()
  if (submit) processPosts(posts, auto)
  else {
    reset()
    preparePosts(posts)
  }
}

function paste(text) {
  const incoming = parseLinks(text)
  if (!incoming.length) {
    syncField()
    if (parseShortLinks(text).length) {
      field.value = text.trim()
      syncField()
      expandShortLinks(text, quick.checked, quick.checked)
      return
    }
    notice('Không tìm thấy liên kết bài đăng X hoặc Twitter.', true)
    return
  }
  // Keyboards with a private history may insert the links one after another.
  const append = (batch?.pending || batch?.running) && batch.auto && quick.checked
  const keepText = !batch && !quick.checked && field.selectionStart === field.selectionEnd
  const previous = append ? batch.slots.map(s => s.url).join('\n') : keepText ? field.value : ''
  const posts = previous ? parseLinks(previous + '\n' + text) : incoming
  field.value = posts.map(p => p.url).join('\n')
  syncField()
  if (append) {
    for (const post of posts.slice(batch.slots.length)) addPost(post)
  } else if (quick.checked) processPosts(posts, true)
  else {
    reset()
    preparePosts(posts)
  }
}
$('paste').onclick = async () => {
  try {
    paste(await clipboardText(navigator.clipboard))
  } catch {
    field.focus()
    notice('Không đọc được bảng nhớ tạm. Hãy dán trực tiếp vào ô liên kết.', true)
  }
}
document.addEventListener('paste', e => {
  if ($('instructions').open || !e.clipboardData) return
  const text = e.clipboardData.getData('text/plain') || e.clipboardData.getData('text/uri-list')
  if (!text) return
  e.preventDefault()
  paste(text)
})
field.oninput = e => {
  // Some mobile keyboards commit a full clipboard entry as an insertText event.
  if (e.inputType === 'insertFromPaste' || (e.data?.length > 10 && parseLinks(e.data).length)) {
    paste(e.data || field.value)
    return
  }
  reset()
  syncField()
}
field.onkeydown = e => {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault()
    if (!$('submit').disabled) $('form').requestSubmit()
  }
}
$('form').onsubmit = e => {
  e.preventDefault()
  const posts = parseLinks(field.value)
  if (!posts.length) {
    if (parseShortLinks(field.value).length) {
      expandShortLinks(field.value, true, quick.checked)
      return
    }
    notice('Hãy dán liên kết bài đăng từ x.com hoặc twitter.com.', true)
    field.focus()
    return
  }
  processPosts(posts, quick.checked)
}

function updateAll() {
  const files = batch.files
  const left = files.filter(f => f.lastSent !== f.select.value)
  $('all-label').textContent = left.length && left.length < files.length ? 'Tải phần còn lại' : 'Tải tất cả'
  $('all').disabled = batch.running
  $('submit').disabled = batch.running || batch.pending > 0
}

$('all').onclick = () => {
  const left = batch.files.filter(f => f.lastSent !== f.select.value)
  enqueue(left.length ? left : batch.files)
}

function enqueue(files) {
  for (const file of files) {
    if (file.button.disabled) continue
    batch.sent.add(file)
    file.button.disabled = true
    file.select.disabled = true
    file.state.textContent = 'Đang chờ'
    file.state.classList.remove('error')
    file.original.hidden = true
    batch.queue.push(file)
  }
  if (!batch.running) runQueue(batch)
}

function unlock(file) {
  file.button.disabled = false
  file.select.disabled = file.options.length === 1
}

async function runQueue(current) {
  current.running = true
  quality.disabled = true
  updateAll()
  let position = 0
  let failed = false
  while (current.queue.length) {
    const file = current.queue.shift()
    const key = file.select.value
    position++
    const total = position + current.queue.length
    const progress = text => {
      file.state.textContent = text
      $('count').textContent = text + ' ' + position + '/' + total
    }
    if (total > 1) notice('Nếu được hỏi, hãy cho phép trình duyệt tải nhiều tệp.')
    let result
    try {
      result = await sendFile({ ...file.options.find(o => o.key === key), directOnly: file.directOnly }, current.controller.signal, progress)
    } catch {
      if (current !== batch) return
      result = 'unknown'
    }
    if (current !== batch) return
    unlock(file)
    if (result === 'sent') {
      file.lastSent = key
      file.state.textContent = 'Đã gửi'
      continue
    }
    failed = true
    file.lastSent = null
    file.state.textContent = result === 'failed' ? 'Tải bị ngắt' : 'Chưa xác nhận'
    file.state.classList.add('error')
    if (file.directOnly) {
      file.state.textContent = 'Không tải trực tiếp được.'
      file.original.href = file.options.find(o => o.key === key).src
      file.original.hidden = false
    }
    if (result === 'unknown') {
      // Avoid firing the rest if the browser is blocking automatic downloads.
      for (const waiting of current.queue.splice(0)) {
        unlock(waiting)
        waiting.state.textContent = 'Chưa tải'
      }
    }
  }
  current.running = false
  quality.disabled = false
  updateAll()
  if (!current.pending) $('count').textContent = current.files.length + ' tệp có thể tải'
  if (failed && current.files.some(f => !f.original.hidden)) notice('Nếu tải trực tiếp không được, hãy chọn Mở file gốc.', true)
  else if (failed) notice('Hãy kiểm tra mục tải xuống và nhấn Tải ở tệp còn thiếu.', true)
  else notice(position > 1 ? 'Đã gửi từng tệp. Nếu trình duyệt chặn, hãy nhấn Tải ở tệp còn thiếu.' : 'Đã gửi tệp đến trình duyệt.')
}

function fileRow(item, author, index, total, directOnly) {
  const row = node('div', 'file')
  const thumb = node('div', 'thumb')
  if (item.preview) {
    const img = node('img')
    img.alt = ''
    img.src = item.preview
    img.loading = 'lazy'
    img.onerror = () => img.remove()
    thumb.append(img)
  }
  const info = node('div', 'info')
  const type = { video: 'Video', gif: 'GIF', photo: 'Ảnh' }[item.type]
  const name = (author ? '@' + author : type) + (total > 1 ? ' · ' + (index + 1) : '')
  const seconds = Math.round(item.duration)
  const duration = seconds ? ' · ' + Math.floor(seconds / 60) + ':' + String(seconds % 60).padStart(2, '0') : ''
  info.append(node('b', '', name), node('span', '', type + ' · ' + item.options[0].extension.toUpperCase() + duration))
  const select = node('select', 'resolution')
  select.setAttribute('aria-label', 'Chất lượng ' + name)
  for (const o of item.options) {
    const label = o.quality ? o.quality + 'p' : 'Ảnh gốc'
    select.add(new Option(item.type !== 'photo' && !o.quality ? 'Gốc' : label, o.key))
  }
  select.value = choose(item.options, quality.value).key
  select.disabled = item.options.length === 1
  const button = node('button', 'save')
  button.type = 'button'
  button.setAttribute('aria-label', 'Tải ' + name)
  button.append($('submit').querySelector('svg').cloneNode(true), node('span', '', 'Tải'))
  const state = node('small', 'file-state')
  const original = node('a', '', 'Mở file gốc')
  original.target = '_blank'
  original.rel = 'noopener noreferrer'
  original.hidden = true
  info.append(state, original)
  const file = { row, select, button, state, original, directOnly, options: item.options }
  button.onclick = () => enqueue([file])
  select.onchange = () => {
    original.hidden = true
    state.textContent = file.lastSent === select.value ? 'Đã gửi' : ''
    state.classList.remove('error')
    updateAll()
  }
  row.append(thumb, info, select, button)
  return file
}

async function lookup(entry, current) {
  const {id, slot} = entry
  const waiting = node('div', 'waiting')
  const label = '…' + id.slice(-6) + ' · '
  slot.replaceChildren(waiting)
  try {
    const post = await readPost(id, current.controller.signal, text => {
      waiting.textContent = label + text
    })
    const files = post.media.map((item, i) => fileRow(item, post.author, i, post.media.length, post.directOnly === true))
    slot.replaceChildren(...files.map(f => f.row))
    return files
  } catch (e) {
    if (current.controller.signal.aborted) return []
    const retry = node('button', 'retry', 'Thử lại')
    retry.type = 'button'
    retry.onclick = () => loadSlot(current, entry)
    const problem = node('div', 'problem')
    problem.append(node('span', '', label + e.message), retry)
    slot.replaceChildren(problem)
    return []
  }
}

async function loadSlot(current, entry) {
  current.pending++
  $('count').textContent = 'Đang đọc ' + current.pending + ' bài đăng…'
  $('all').hidden = true
  $('submit').disabled = true
  entry.files = await lookup(entry, current)
  if (current !== batch) return
  current.files = current.slots.flatMap(s => s.files)
  const count = current.files.length
  if (--current.pending) {
    $('count').textContent = 'Đang đọc ' + current.pending + ' bài đăng…'
    return
  }
  $('count').textContent = count ? count + ' tệp có thể tải' : 'Chưa tải được dữ liệu'
  $('all').hidden = count < 2
  updateAll()
  const fresh = current.files.filter(f => !current.sent.has(f))
  if (current.auto && fresh.length) {
    enqueue(fresh)
  } else {
    notice(count ? 'Chọn chất lượng và tải tệp bên dưới.' : 'Bạn có thể thử lại từng bài đăng bên dưới.', !count)
  }
}

function addPost(post) {
  const entry = { ...post, slot: node('div', 'slot'), files: [] }
  batch.slots.push(entry)
  $('list').append(entry.slot)
  loadSlot(batch, entry)
}

function processPosts(posts, auto) {
  reset()
  batch = {
    controller: new AbortController(), auto, pending: 0, files: [], slots: [],
    sent: new Set(), queue: [], running: false
  }
  field.blur()
  $('results').hidden = false
  posts.forEach(addPost)
}
