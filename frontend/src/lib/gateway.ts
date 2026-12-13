type Handler = (t: string, d: any) => void

// The browser can't see websocket pings, and a socket that died silently (Mac
// asleep, Wi-Fi switching, NAT timeout) can look open for minutes. So the app
// pings on its own and reconnects when pongs stop coming.
const HEARTBEAT = 10_000
const PONG_TIMEOUT = 8_000

/** Single websocket to the backend with automatic reconnect. */
export class Gateway {
  private ws: WebSocket | null = null
  private token: string
  private handler: Handler
  private onStatus: (connected: boolean) => void
  private retry = 0
  private closed = false
  private timer: number | undefined
  private beat: number | undefined
  private lastSeen = 0
  private pingAt = 0

  constructor(token: string, handler: Handler, onStatus: (connected: boolean) => void) {
    this.token = token
    this.handler = handler
    this.onStatus = onStatus
    window.addEventListener('online', this.reconnectNow)
    document.addEventListener('visibilitychange', this.checkNow)
    this.connect()
  }

  private connect() {
    clearTimeout(this.timer)
    const proto = location.protocol === 'https:' ? 'wss' : 'ws'
    const ws = new WebSocket(`${proto}://${location.host}/ws?token=${encodeURIComponent(this.token)}`)
    this.ws = ws
    // A connect that hangs (captive portal, dead route) is retried instead of waited on.
    window.setTimeout(() => ws.readyState === WebSocket.CONNECTING && this.dropped(ws), 10_000)
    ws.onopen = () => {
      this.retry = 0
      this.lastSeen = Date.now()
      this.pingAt = 0
      this.onStatus(true)
      clearInterval(this.beat)
      this.beat = window.setInterval(this.checkNow, HEARTBEAT)
    }
    ws.onmessage = (e) => {
      this.lastSeen = Date.now()
      try {
        const { t, d } = JSON.parse(e.data)
        if (t !== 'pong') this.handler(t, d)
      } catch (err) {
        console.error('gateway', err)
      }
    }
    ws.onclose = () => this.dropped(ws)
  }

  /** Forgets ws and schedules a reconnect. A silently dead socket can take long to fire onclose, so it isn't waited for. */
  private dropped(ws: WebSocket) {
    if (this.ws !== ws) return
    ws.onopen = ws.onmessage = ws.onclose = null
    this.ws = null
    clearInterval(this.beat)
    if (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING) ws.close()
    this.onStatus(false)
    if (this.closed) return
    // Fast first retries: a blip should cost a second, not ten.
    const delay = Math.min(5_000, 250 * 2 ** this.retry++)
    this.timer = window.setTimeout(() => this.connect(), delay)
  }

  private checkNow = () => {
    const ws = this.ws
    if (!ws || ws.readyState !== WebSocket.OPEN) return
    // Measured from the ping, not the last message: hidden tabs run timers late,
    // and a long gap between checks says nothing about the socket.
    if (this.pingAt > this.lastSeen) {
      if (Date.now() - this.pingAt > PONG_TIMEOUT) this.dropped(ws)
      return
    }
    this.pingAt = Date.now()
    ws.send('{"t":"ping"}')
  }

  /** The network came back: don't wait for the backoff. */
  private reconnectNow = () => {
    if (this.closed) return
    if (this.ws) return this.checkNow()
    this.retry = 0
    this.connect()
  }

  get connected() {
    return this.ws?.readyState === WebSocket.OPEN
  }

  send(t: string, d?: unknown) {
    if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify({ t, d }))
  }

  close() {
    this.closed = true
    clearTimeout(this.timer)
    clearInterval(this.beat)
    window.removeEventListener('online', this.reconnectNow)
    document.removeEventListener('visibilitychange', this.checkNow)
    const ws = this.ws
    this.ws = null
    if (ws) {
      ws.onclose = null
      ws.close()
    }
  }
}
