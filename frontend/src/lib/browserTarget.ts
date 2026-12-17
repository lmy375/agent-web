export type BrowserTarget =
  | { kind: 'local'; src: string }
  | { kind: 'remote'; url: string }
  | { kind: 'invalid' }

function previewURL(path: string, suffix: string): string {
  const encoded = path
    .split('/')
    .map((segment, index) => (index === 0 ? segment : encodeURIComponent(segment)))
    .join('/')
  return `/api/files/preview${encoded}${suffix}`
}

function splitSuffix(value: string): [string, string] {
  const index = value.search(/[?#]/)
  return index < 0 ? [value, ''] : [value.slice(0, index), value.slice(index)]
}

/** Turn what the address bar holds into an iframe source: an http(s) URL, or
 *  a local file path mapped onto the preview route. Relative paths resolve
 *  against the active thread's directory. */
export function resolveBrowserTarget(raw: string, root: string | null): BrowserTarget | null {
  const value = raw.trim()
  if (!value) return null

  if (/^file:\/\//i.test(value)) {
    try {
      const parsed = new URL(value)
      return { kind: 'local', src: previewURL(decodeURIComponent(parsed.pathname), parsed.search + parsed.hash) }
    } catch {
      return { kind: 'invalid' }
    }
  }
  if (/^https?:\/\//i.test(value)) {
    try {
      const parsed = new URL(value)
      if (!parsed.hostname) return { kind: 'invalid' }
      return { kind: 'remote', url: parsed.href }
    } catch {
      return { kind: 'invalid' }
    }
  }

  const [pathPart, suffix] = splitSuffix(value)
  const hostPattern = /^(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\])(?::\d+)?(?:\/|$)/i
  const domainPattern = /^(?:[a-z0-9-]+\.)+[a-z]{2,}(?::\d+)?(?:\/|$)/i
  const localFile = /\.(?:html?|xhtml)$/i.test(pathPart)
  const hostLike = hostPattern.test(pathPart) || (!localFile && domainPattern.test(pathPart))
  if (hostLike) return { kind: 'remote', url: `http://${value}` }

  let path = pathPart
  if (!path.startsWith('/') && !path.startsWith('~/')) {
    if (root === null) return { kind: 'invalid' }
    path = `${root.replace(/\/+$/, '')}/${path.replace(/^\.\//, '')}`
  }
  return { kind: 'local', src: previewURL(path, suffix) }
}