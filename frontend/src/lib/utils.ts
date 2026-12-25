import { clsx, type ClassValue } from 'clsx'
import { twMerge } from 'tailwind-merge'

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

export function truncate(s: string, n = 80): string {
  return s.length > n ? s.slice(0, n - 1) + '…' : s
}

/** Token counts, short enough to sit in a status line: 940, 12k, 181.6k, 2.4M. */
export function compactTokens(n: number): string {
  if (n < 1000) return String(n)
  const [value, unit] = n < 1_000_000 ? [n / 1000, 'k'] : [n / 1_000_000, 'M']
  return String(Math.round(value * 10) / 10) + unit
}

/**
 * A harness spells its own knobs, so they arrive as parameter names --
 * `acceptEdits`, `on-request`, `permission-mode` -- which read as typos in a row
 * of controls. Only the shown label is rewritten; the value handed back is still
 * the harness's own word, exactly as it was declared.
 */
export function displayGroup<T extends { label: string; options: { label: string }[] }>(group: T): T {
  return {
    ...group,
    label: sentence(group.label),
    options: group.options.map((option) => ({ ...option, label: sentence(option.label) })),
  }
}

/** `acceptEdits` -> `Accept edits`, `danger-full-access` -> `Danger full access`. */
function sentence(label: string): string {
  const words = label
    .replace(/[-_]+/g, ' ')
    .replace(/([a-z\d])([A-Z])/g, '$1 $2')
    .trim()
    .toLowerCase()
  return words.charAt(0).toUpperCase() + words.slice(1)
}

/** Last segment of a POSIX path; "/" for the filesystem root. */
export function baseName(path: string): string {
  const trimmed = path.replace(/\/+$/, '')
  return trimmed.slice(trimmed.lastIndexOf('/') + 1) || '/'
}

/** Keep the leading directory and fill the remaining width from the tail,
 *  e.g. `/xxx/1/2/3/4/5/6/7` -> `/xxx/.../5/6/7`. */
export function shortenPath(path: string, max = 24): string {
  return fitPath(path, max, (value) => value.length)
}

/** Pixel-width version of `shortenPath`, for layouts that know their width. */
export function shortenPathByWidth(path: string, width: number, measure: (value: string) => number): string {
  return fitPath(path, width, measure)
}

function fitPath(path: string, limit: number, measure: (value: string) => number): string {
  const clean = path.length > 1 ? path.replace(/\/+$/, '') : path
  if (measure(clean) <= limit) return clean
  const ellipsis = '...'
  if (measure(ellipsis) >= limit) return ellipsis
  const segments = clean.split('/').filter(Boolean)
  const head = segments[0]
  if (!head) return clean
  const root = clean.startsWith('/') ? `/${head}` : head
  const rest = segments.slice(1)
  const middle = `${root}/${ellipsis}`
  const truncatedTail = () => {
    let suffix = ''
    for (let i = clean.length - 1; i >= 0; i -= 1) {
      const next = clean[i] + suffix
      if (measure(`${ellipsis}${next}`) > limit) break
      suffix = next
    }
    return `${ellipsis}${suffix}`
  }
  if (!rest.length || measure(middle) > limit) return truncatedTail()
  const prefix = `${middle}/`
  const tail: string[] = []
  for (let i = rest.length - 1; i >= 0; i -= 1) {
    const next = [rest[i], ...tail].join('/')
    if (measure(`${prefix}${next}`) > limit) break
    tail.unshift(rest[i])
  }
  if (tail.length) return `${prefix}${tail.join('/')}`
  const last = rest[rest.length - 1]
  let suffix = ''
  for (let i = last.length - 1; i >= 0; i -= 1) {
    const next = last[i] + suffix
    if (measure(`${prefix}${next}`) > limit) break
    suffix = next
  }
  return `${prefix}${suffix}`
}

/** `/Users/me/code` -> `~/code`, so paths stay readable in a narrow sidebar. */
export function homeRelative(path: string, home?: string | null): string {
  if (!home) return path
  if (path === home) return '~'
  return path.startsWith(home + '/') ? '~' + path.slice(home.length) : path
}

/** localStorage that never throws. It is unavailable in private mode and some
 *  embedded webviews, and every value here is a convenience, never real state. */
export const storage = {
  get(key: string): string | null {
    try {
      return localStorage.getItem(key)
    } catch {
      return null
    }
  },
  set(key: string, value: string) {
    try {
      localStorage.setItem(key, value)
    } catch {
      /* the preference just will not survive a reload */
    }
  },
}
