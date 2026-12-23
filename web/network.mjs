// 'online' accelerates a retry. A timer also works through a Wi-Fi/cellular
// handover when the browser never reports an offline state.
export function waitForNetwork(ms, signal) {
  return new Promise((resolve, reject) => {
    const finish = () => {
      clearTimeout(timer)
      window.removeEventListener('online', finish)
      signal.removeEventListener('abort', finish)
      if (signal.aborted) reject(signal.reason)
      else resolve()
    }
    const timer = setTimeout(finish, ms)
    window.addEventListener('online', finish)
    signal.addEventListener('abort', finish)
    if (signal.aborted) finish()
  })
}

export async function requestWithTimeout(signal, read) {
  if (signal.aborted) throw signal.reason
  const attempt = new AbortController()
  const stop = () => attempt.abort()
  const timer = setTimeout(stop, 26000)
  signal.addEventListener('abort', stop)
  window.addEventListener('offline', stop)
  try {
    return await read(attempt.signal)
  } finally {
    clearTimeout(timer)
    signal.removeEventListener('abort', stop)
    window.removeEventListener('offline', stop)
  }
}

function fetchPost(id, signal) {
  return requestWithTimeout(signal, async attempt => {
    const response = await fetch('/api/posts/' + id, { signal: attempt })
    const data = await response.json()
    if (response.ok && Array.isArray(data.media)) return { post: data }
    if (typeof data.error === 'string') return { error: data.error, status: response.status }
    throw new Error('Invalid response')
  })
}

// Start the lookup while the user is choosing a quality in manual mode.
// Share the in-flight request with Submit. Never cache a failed attempt.
const prepared = new Map()
export function preparePosts(posts) {
  if (!navigator.onLine) return
  for (const [id, task] of prepared) {
    if (posts.some(post => post.id === id) && task.expires > Date.now()) continue
    task.controller.abort()
    prepared.delete(id)
  }
  for (const {id} of posts) {
    if (prepared.has(id)) continue
    const controller = new AbortController()
    const result = fetchPost(id, controller.signal).then(r => (r.post ? r : null), () => null)
    prepared.set(id, { controller, result, expires: Date.now() + 60000 })
  }
}

export async function readPost(id, signal, progress) {
  const delays = [700, 1600, 3200, 6000]
  let failures = 0
  let serverRetries = 0
  for (;;) {
    if (signal.aborted) throw signal.reason
    if (!navigator.onLine) {
      progress('Mất kết nối. Sẽ tự thử lại khi có mạng…')
      await waitForNetwork(6000, signal)
      failures = 0
    }
    progress('Đang đọc bài đăng…')
    let result
    try {
      const task = prepared.get(id)
      prepared.delete(id)
      if (task && task.expires > Date.now()) result = await task.result
      if (!result) result = await fetchPost(id, signal)
    } catch {
      if (signal.aborted) throw signal.reason
      if (!navigator.onLine) continue
      if (failures >= delays.length) {
        throw new Error('Chưa kết nối được với máy chủ. Hãy kiểm tra mạng và thử lại.')
      }
      progress('Kết nối gián đoạn. Đang thử lại…')
      await waitForNetwork(delays[failures++], signal)
      continue
    }
    if (result.post) return result.post
    // Retry temporary upstream errors, never retry a confirmed missing post.
    if ((result.status >= 500 || result.status === 429) && serverRetries++ === 0) {
      progress('Máy chủ tạm thời chưa phản hồi. Đang thử lại…')
      await waitForNetwork(result.status === 429 ? 5500 : 1600, signal)
      continue
    }
    throw new Error(result.error)
  }
}

export async function resolveShortLink(target, signal) {
  const rawUrl = typeof target === 'string'
    ? (target.startsWith('http') ? target : 'https://t.co/' + target)
    : target?.url
  if (!rawUrl) return null
  return requestWithTimeout(signal, async attempt => {
    const response = await fetch('/api/resolve?url=' + encodeURIComponent(rawUrl), { signal: attempt, cache: 'no-store' })
    const data = await response.json()
    if (response.ok && data.id && data.url) return data
    return null
  })
}
