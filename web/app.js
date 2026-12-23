import { parseLinks, parseShortLinks, choose, clipboardText } from './links.mjs'
import { readPost, preparePosts, resolveShortLink } from './network.mjs'
import { sendFile } from './download.mjs'
import { loadHistory, saveHistory, pushHistory, removeHistory } from './history.mjs'

const $ = id => document.getElementById(id)
const field = $('links'), quick = $('quick'), quality = $('quality')
const message = $('message'), hint = message.querySelector('span')
const baseHint = hint.textContent

let batch = null
let resolveController = null
let recent = loadHistory()
const recentRows = new Map()
const downloadQueue = []
let downloading = false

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
  notice(quick.checked ? 'Dán liên kết để tự tải, tự xóa ô nhập và lưu vào 10 media gần nhất.' : baseHint)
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
  resolveController = null
  if (batch) {
    batch.controller.abort()
    for (let i = downloadQueue.length - 1; i >= 0; i--) {
      if (downloadQueue[i].batch === batch) downloadQueue.splice(i, 1)
    }
    batch = null
  }
  quality.disabled = downloading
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

// --- Recent 10 media history (localStorage only, no database) ---

function historyRecord(file, key) {
  return {
    uid: file.uid,
    postId: file.postId,
    author: file.author,
    index: file.index,
    total: file.total,
    type: file.type,
    preview: file.preview,
    duration: file.duration,
    directOnly: file.directOnly,
    selectedKey: key,
    options: file.options,
    savedAt: Date.now()
  }
}

function renderHistory() {
  const section = $('recent')
  const list = $('recent-list')
  if (!recent.length) {
    recentRows.clear()
    list.replaceChildren()
    section.hidden = true
    return
  }
  const activeUids = new Set(recent.map(item => item.uid))
  for (const uid of [...recentRows.keys()]) {
    if (!activeUids.has(uid)) recentRows.delete(uid)
  }
  const nodes = recent.map(entry => {
    let rowFile = recentRows.get(entry.uid)
    if (!rowFile || (!rowFile.button.disabled && rowFile.savedAt !== entry.savedAt)) {
      rowFile = fileRow(entry, entry.author, entry.index, entry.total, entry.directOnly, {
        isHistory: true,
        selectedKey: entry.selectedKey,
        savedAt: entry.savedAt
      })
      recentRows.set(entry.uid, rowFile)
    }
    return rowFile.row
  })
  list.replaceChildren(...nodes)
  section.hidden = false
}

function recordHistory(file, key) {
  recent = saveHistory(pushHistory(recent, historyRecord(file, key)))
  renderHistory()
}

function deleteHistoryItem(uid) {
  const rowFile = recentRows.get(uid)
  if (rowFile) {
    rowFile.removed = true
    rowFile.controller?.abort()
    for (let i = downloadQueue.length - 1; i >= 0; i--) {
      if (downloadQueue[i] === rowFile) downloadQueue.splice(i, 1)
    }
  }
  recent = saveHistory(removeHistory(recent, uid))
  renderHistory()
}

$('clear-history').onclick = () => {
  for (const rowFile of recentRows.values()) {
    rowFile.removed = true
    rowFile.controller?.abort()
  }
  for (let i = downloadQueue.length - 1; i >= 0; i--) {
    if (downloadQueue[i].isHistory) downloadQueue.splice(i, 1)
  }
  recent = saveHistory([])
  renderHistory()
}

renderHistory()

// --- Link input & continuous quick-paste ---

function submitQuick(posts) {
  field.value = ''
  syncField()
  if (batch?.auto) {
    const activeIds = new Set(batch.slots.map(s => s.id))
    const fresh = posts.filter(p => !activeIds.has(p.id))
    if (!fresh.length) {
      notice('Liên kết này đang được tải. Bạn có thể dán liên kết khác.')
      return
    }
    $('results').hidden = false
    for (const post of fresh) addPost(post)
    notice('Đang tải nhanh… Bạn có thể dán tiếp liên kết khác.')
    return
  }
  processPosts(posts, true)
  notice('Đang tải nhanh… Bạn có thể dán tiếp liên kết khác.')
}

async function expandShortLinks(text, submit, auto) {
  const shorts = parseShortLinks(text)
  if (!shorts.length) return
  if (auto) {
    field.value = ''
    syncField()
    notice('Đang mở rộng liên kết rút gọn… Bạn có thể dán tiếp liên kết khác.')
    const resolved = await Promise.all(shorts.map(s => resolveShortLink(s, new AbortController().signal).catch(() => null)))
    const urls = resolved.filter(Boolean).map(r => r.url)
    const posts = urls.length ? parseLinks(urls.join('\n')) : []
    if (!posts.length) {
      notice('Không tìm thấy liên kết hợp lệ từ X, TikTok, Instagram hoặc Facebook.', true)
      return
    }
    submitQuick(posts)
    return
  }
  resolveController?.abort()
  resolveController = new AbortController()
  const { signal } = resolveController
  notice('Đang mở rộng liên kết rút gọn…')
  const resolved = await Promise.all(shorts.map(s => resolveShortLink(s, signal).catch(() => null)))
  if (signal.aborted) return
  const urls = resolved.filter(Boolean).map(r => r.url)
  if (!urls.length) {
    notice('Không tìm thấy liên kết hợp lệ từ X, TikTok, Instagram hoặc Facebook.', true)
    return
  }
  const posts = parseLinks(urls.join('\n'))
  if (!posts.length) {
    notice('Không tìm thấy liên kết hợp lệ từ X, TikTok, Instagram hoặc Facebook.', true)
    return
  }
  field.value = posts.map(p => p.url).join('\n')
  syncField()
  if (submit) processPosts(posts, false)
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
      if (!quick.checked) {
        field.value = text.trim()
        syncField()
      }
      expandShortLinks(text, quick.checked, quick.checked)
      return
    }
    if (quick.checked) {
      field.value = ''
      syncField()
    }
    notice('Không tìm thấy liên kết hợp lệ từ X, TikTok, Instagram hoặc Facebook.', true)
    return
  }
  if (quick.checked) {
    submitQuick(incoming)
    return
  }
  // Keyboards with a private history may insert the links one after another.
  const keepText = !batch && field.selectionStart === field.selectionEnd
  const previous = keepText ? field.value : ''
  const posts = previous ? parseLinks(previous + '\n' + text) : incoming
  field.value = posts.map(p => p.url).join('\n')
  syncField()
  reset()
  preparePosts(posts)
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
  if (e.inputType === 'insertFromPaste' || (e.data?.length > 10 && (parseLinks(e.data).length || parseShortLinks(e.data).length))) {
    paste(e.data || field.value)
    return
  }
  if (!quick.checked) reset()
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
    notice('Hãy dán liên kết bài đăng từ X, TikTok, Instagram hoặc Facebook.', true)
    field.focus()
    return
  }
  if (quick.checked) submitQuick(posts)
  else processPosts(posts, false)
}

// --- Batch & sequential download queue ---

function updateAll() {
  if (!batch) {
    $('submit').disabled = false
    return
  }
  const files = batch.files
  const left = files.filter(f => f.lastSent !== f.select.value)
  $('all-label').textContent = left.length && left.length < files.length ? 'Tải phần còn lại' : 'Tải tất cả'
  $('all').hidden = batch.auto || files.length < 2
  $('all').disabled = batch.running
  $('submit').disabled = !batch.auto && (batch.running || batch.pending > 0)
}

$('all').onclick = () => {
  if (!batch) return
  const left = batch.files.filter(f => f.lastSent !== f.select.value)
  enqueue(left.length ? left : batch.files)
}

function enqueue(files) {
  for (const file of files) {
    if (file.button.disabled) continue
    if (file.batch) file.batch.sent.add(file)
    file.button.disabled = true
    file.select.disabled = true
    file.state.textContent = 'Đang chờ'
    file.state.classList.remove('error')
    file.original.hidden = true
    downloadQueue.push(file)
  }
  if (!downloading) runQueue()
}

function unlock(file) {
  file.button.disabled = false
  file.select.disabled = file.options.length === 1
}

function pruneQuickFile(file) {
  const current = file.batch
  if (!current || !current.auto || current !== batch) return
  const entry = file.entry
  file.row.remove()
  entry.files = entry.files.filter(f => f !== file)
  if (!entry.files.length && !entry.loading) {
    entry.slot.remove()
    current.slots = current.slots.filter(s => s !== entry)
  }
  current.files = current.slots.flatMap(s => s.files)
  if (!current.pending && !current.slots.length) {
    $('results').hidden = true
    $('list').replaceChildren()
    batch = null
    updateAll()
  }
}

async function runQueue() {
  downloading = true
  quality.disabled = true
  let position = 0
  let batchFailed = false
  let lastBatch = null
  let movedQuick = 0
  while (downloadQueue.length) {
    const file = downloadQueue.shift()
    const current = file.batch
    if (current && current !== batch) continue
    if (file.isHistory && file.removed) continue
    if (current) {
      current.running = true
      lastBatch = current
      updateAll()
    }
    const key = file.select.value
    const option = file.options.find(o => o.key === key) || file.options[0]
    position++
    const total = position + downloadQueue.length
    const progress = text => {
      file.state.textContent = text
      if (current && current === batch) {
        $('count').textContent = current.auto
          ? text + '…'
          : text + ' ' + position + '/' + total
      }
    }
    if (total > 1) notice('Nếu được hỏi, hãy cho phép trình duyệt tải nhiều tệp.')
    const controller = current ? current.controller : (file.controller = new AbortController())
    let result
    try {
      result = await sendFile({ ...option, directOnly: file.directOnly }, controller.signal, progress)
    } catch {
      if (current && current !== batch) continue
      result = 'unknown'
    }
    if (current && current !== batch) continue
    unlock(file)
    if (result === 'sent') {
      file.lastSent = key
      file.state.textContent = 'Đã gửi'
      if (file.isHistory) {
        const entry = recent.find(r => r.uid === file.uid)
        if (entry && entry.selectedKey !== key) {
          entry.selectedKey = key
          recent = saveHistory(recent)
        }
      } else {
        recordHistory(file, key)
        if (current?.auto) {
          movedQuick++
          pruneQuickFile(file)
        }
      }
      continue
    }
    if (current) batchFailed = true
    file.lastSent = null
    file.state.textContent = result === 'failed' ? 'Tải bị ngắt' : 'Chưa xác nhận'
    file.state.classList.add('error')
    if (file.directOnly) {
      file.state.textContent = 'Không tải trực tiếp được.'
      file.original.href = option.src
      file.original.hidden = false
    }
    if (result === 'unknown' && current) {
      // Avoid firing the rest if the browser is blocking automatic downloads.
      for (let i = downloadQueue.length - 1; i >= 0; i--) {
        if (downloadQueue[i].batch === current) {
          const waiting = downloadQueue.splice(i, 1)[0]
          unlock(waiting)
          waiting.state.textContent = 'Chưa tải'
        }
      }
    }
  }
  downloading = false
  quality.disabled = false
  if (lastBatch && lastBatch === batch) {
    lastBatch.running = false
    updateAll()
    if (!lastBatch.pending) {
      $('count').textContent = lastBatch.files.length
        ? lastBatch.files.length + ' tệp có thể tải'
        : 'Chưa tải được dữ liệu'
    }
  } else {
    updateAll()
  }
  if (batchFailed && batch?.files.some(f => !f.original.hidden)) {
    notice('Nếu tải trực tiếp không được, hãy chọn Mở file gốc.', true)
  } else if (batchFailed) {
    notice('Hãy kiểm tra mục tải xuống và nhấn Tải ở tệp còn thiếu.', true)
  } else if (movedQuick > 0 && !batch) {
    notice('Đã tải xong và chuyển vào 10 media gần nhất. Có thể dán tiếp liên kết mới.')
  } else if (position > 0) {
    notice(position > 1 ? 'Đã gửi từng tệp. Nếu trình duyệt chặn, hãy nhấn Tải ở tệp còn thiếu.' : 'Đã gửi tệp đến trình duyệt.')
  }
}

function fileRow(item, author, index, total, directOnly, meta = {}) {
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
  const type = { video: 'Video', gif: 'GIF', photo: 'Ảnh' }[item.type] || 'Tệp'
  const name = (author ? '@' + author : type) + (total > 1 ? ' · ' + (index + 1) : '')
  const seconds = Math.round(item.duration || 0)
  const duration = seconds ? ' · ' + Math.floor(seconds / 60) + ':' + String(seconds % 60).padStart(2, '0') : ''
  info.append(node('b', '', name), node('span', '', type + ' · ' + item.options[0].extension.toUpperCase() + duration))
  const select = node('select', 'resolution')
  select.setAttribute('aria-label', 'Chất lượng ' + name)
  for (const o of item.options) {
    const label = o.quality ? o.quality + 'p' : 'Ảnh gốc'
    select.add(new Option(item.type !== 'photo' && !o.quality ? 'Gốc' : label, o.key))
  }
  select.value = meta.selectedKey && item.options.some(o => o.key === meta.selectedKey)
    ? meta.selectedKey
    : choose(item.options, quality.value).key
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
  const postId = meta.postId || item.postId || item.options[0].key.split('/')[0]
  const uid = item.uid || `${postId}/${index + 1}`
  const file = {
    row, select, button, state, original, directOnly, options: item.options,
    uid, postId, author, index, total, type: item.type, preview: item.preview || '',
    duration: item.duration || 0, batch: meta.batch || null, entry: meta.entry || null,
    isHistory: meta.isHistory === true, savedAt: meta.savedAt || 0
  }
  button.onclick = () => enqueue([file])
  original.onclick = () => {
    if (!file.isHistory) recordHistory(file, select.value)
  }
  select.onchange = () => {
    original.hidden = true
    state.textContent = file.lastSent === select.value ? 'Đã gửi' : ''
    state.classList.remove('error')
    if (file.isHistory) {
      const saved = recent.find(r => r.uid === file.uid)
      if (saved) {
        saved.selectedKey = select.value
        recent = saveHistory(recent)
      }
    } else {
      updateAll()
    }
  }
  row.append(thumb, info, select, button)
  if (file.isHistory) {
    const removeBtn = node('button', 'remove')
    removeBtn.type = 'button'
    removeBtn.ariaLabel = removeBtn.title = 'Xóa khỏi lịch sử'
    const icon = document.createElementNS('http://www.w3.org/2000/svg', 'svg')
    const use = document.createElementNS('http://www.w3.org/2000/svg', 'use')
    use.setAttribute('href', '#close')
    icon.append(use)
    removeBtn.append(icon)
    removeBtn.onclick = () => deleteHistoryItem(file.uid)
    row.append(removeBtn)
  }
  return file
}

async function lookup(entry, current) {
  const { id, slot } = entry
  const waiting = node('div', 'waiting')
  const label = '…' + id.slice(-6) + ' · '
  slot.replaceChildren(waiting)
  try {
    const post = await readPost(id, current.controller.signal, text => {
      waiting.textContent = label + text
    })
    const files = post.media.map((item, i) => fileRow(item, post.author, i, post.media.length, post.directOnly === true, {
      postId: post.id || id,
      batch: current,
      entry
    }))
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
  entry.loading = true
  $('count').textContent = current.auto
    ? 'Đang tải nhanh ' + current.pending + ' bài đăng…'
    : 'Đang đọc ' + current.pending + ' bài đăng…'
  $('all').hidden = true
  if (!current.auto) $('submit').disabled = true
  entry.files = await lookup(entry, current)
  entry.loading = false
  if (current !== batch) return
  current.files = current.slots.flatMap(s => s.files)
  current.pending--
  if (current.auto) {
    // In quick mode, immediately enqueue newly resolved files without waiting for other pasted links!
    const fresh = entry.files.filter(f => !current.sent.has(f))
    if (fresh.length) enqueue(fresh)
    if (current.pending > 0) {
      $('count').textContent = 'Đang tải nhanh ' + current.pending + ' bài đăng…'
    } else if (current.files.length) {
      $('count').textContent = 'Đang tải nhanh…'
    } else if (current.slots.length) {
      $('count').textContent = 'Chưa tải được dữ liệu'
      notice('Có liên kết chưa đọc được. Bạn có thể thử lại bên dưới hoặc dán tiếp liên kết khác.', true)
    }
    updateAll()
    return
  }
  const count = current.files.length
  if (current.pending) {
    $('count').textContent = 'Đang đọc ' + current.pending + ' bài đăng…'
    return
  }
  $('count').textContent = count ? count + ' tệp có thể tải' : 'Chưa tải được dữ liệu'
  updateAll()
  notice(count ? 'Chọn chất lượng và tải tệp bên dưới.' : 'Bạn có thể thử lại từng bài đăng bên dưới.', !count)
}

function addPost(post) {
  const entry = { ...post, slot: node('div', 'slot'), files: [], loading: false }
  batch.slots.push(entry)
  $('list').append(entry.slot)
  loadSlot(batch, entry)
}

function processPosts(posts, auto) {
  reset()
  batch = {
    controller: new AbortController(), auto, pending: 0, files: [], slots: [],
    sent: new Set(), running: false
  }
  if (!auto) field.blur()
  $('results').hidden = false
  posts.forEach(addPost)
}
