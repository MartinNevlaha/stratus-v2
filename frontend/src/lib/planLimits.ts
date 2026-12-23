// Helpers for the subscription limits panel on the Tím page and the weekly limit in the header.

export type LimitLevel = 'ok' | 'warn' | 'high'

// limitLevel colours a window like the terminal status line: from 70 % yellow, from 90 % red.
export function limitLevel(percent: number): LimitLevel {
  if (percent >= 90) return 'high'
  if (percent >= 70) return 'warn'
  return 'ok'
}

// onWeekday is "on <day>" in Slovak, by Date.getDay().
const onWeekday = ['v nedeľu', 'v pondelok', 'v utorok', 'v stredu', 'vo štvrtok', 'v piatok', 'v sobotu']

// formatReset says when a window resets: a countdown within a day, otherwise weekday and time.
export function formatReset(resetsAt: number, now: number): string {
  const ms = resetsAt * 1000 - now
  if (ms <= 0) return 'teraz'
  const minutes = Math.ceil(ms / 60_000)
  if (minutes < 60) return `o ${minutes} min`
  if (minutes < 24 * 60) {
    const h = Math.floor(minutes / 60)
    const m = minutes % 60
    return m ? `o ${h} h ${m} min` : `o ${h} h`
  }
  const date = new Date(resetsAt * 1000)
  const time = `${String(date.getHours()).padStart(2, '0')}:${String(date.getMinutes()).padStart(2, '0')}`
  return `${onWeekday[date.getDay()]} o ${time}`
}

// formatAgo says how long ago the figures came.
export function formatAgo(updatedAt: string, now: number): string {
  const minutes = Math.floor((now - Date.parse(updatedAt)) / 60_000)
  if (minutes < 1) return 'práve teraz'
  if (minutes < 60) return `pred ${minutes} min`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `pred ${hours} h`
  return `pred ${Math.floor(hours / 24)} d`
}
