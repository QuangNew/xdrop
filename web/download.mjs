import { requestWithTimeout, waitForNetwork } from './network.mjs'

if ('serviceWorker' in navigator) {
  navigator.serviceWorker.register('/sw.js').catch(() => {
    // Without a worker the same URL streams from Go.
  })
}

async function check(id, signal) {
  return requestWithTimeout(signal, async attempt => {
    const res = await fetch('/api/transfers/' + id, { signal: attempt, cache: 'no-store' })
    if (!res.ok) throw new Error('Status unavailable')
    return res.text()
  })
}

export async function sendFile({ key, src, directOnly }, signal, progress) {
  while (!navigator.onLine) {
    progress('Chờ có mạng')
    await waitForNetwork(6000, signal)
  }
  if (signal.aborted) throw signal.reason
  if (directOnly && (!src || !navigator.serviceWorker?.controller)) return 'open-original'
  const id = Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, '0')).join('')
  const frame = document.createElement('iframe')
  frame.hidden = true
  frame.title = 'Tải tệp'
  const params = new URLSearchParams({ transfer: id })
  if (src && navigator.serviceWorker?.controller) params.set('src', src)
  if (directOnly) params.set('directOnly', '1')
  frame.src = '/download/' + key + '?' + params
  document.body.append(frame)
  let missing = 0
  let failures = 0
  try {
    while (!signal.aborted) {
      if (!navigator.onLine) {
        progress('Chờ có mạng')
        await waitForNetwork(6000, signal)
        continue
      }
      progress('Đang tải')
      let status
      try {
        status = await check(id, signal)
        failures = 0
      } catch {
        if (signal.aborted) throw signal.reason
        if (!navigator.onLine) continue
        if (++failures > 4) return 'unknown'
        progress('Đang kết nối lại')
        await waitForNetwork(700 * failures, signal)
        continue
      }
      if (status === 'sent' || status === 'failed') return status
      if (status === 'sending') continue
      // Some browsers prevent the request until the user allows more files.
      if (status !== 'missing' || ++missing > 5) return 'unknown'
      await waitForNetwork(150 * 2 ** (missing - 1), signal)
    }
  } finally {
    // Small attachments can finish on the server before navigation commits.
    setTimeout(() => frame.remove(), 15000)
  }
}
