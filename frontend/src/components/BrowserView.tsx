import { ArrowRight, ExternalLink, Globe, LoaderCircle, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { DisplayError, TranslationKey } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { api } from '@/lib/api'
import { resolveBrowserTarget } from '@/lib/browserTarget'
import { usePanel } from '@/store/panel'
import { Button } from './ui/button'
import { Input } from './ui/field'

type BlockReason =
  | 'x_frame_options'
  | 'frame_ancestors'
  | 'mixed_content'
  | 'unreachable'
  | 'invalid'
  | 'probe_failed'

type View =
  | { status: 'empty' }
  | { status: 'checking'; url: string }
  | { status: 'ready'; kind: 'local' | 'remote'; src: string; url: string }
  | { status: 'error'; reason: BlockReason; url: string }

function asReason(reason: string | undefined): BlockReason {
  switch (reason) {
    case 'x_frame_options':
    case 'frame_ancestors':
    case 'mixed_content':
    case 'unreachable':
      return reason
    default:
      return 'frame_ancestors'
  }
}

function reasonKey(reason: BlockReason): TranslationKey {
  switch (reason) {
    case 'x_frame_options':
    case 'frame_ancestors':
      return 'browserBlockedFrame'
    case 'mixed_content':
      return 'browserBlockedMixed'
    case 'unreachable':
      return 'browserUnreachable'
    case 'invalid':
      return 'browserInvalid'
    default:
      return 'browserBlockedFrame'
  }
}

/** An iframe with an address bar. Local pages go through the preview route
 *  and open in a sandbox; remote pages are checked first because a refused
 *  frame renders nothing and emits no error event. */
export function BrowserView({ root }: { root: string }) {
  const { t, formatError } = useI18n()
  const storedUrl = usePanel((s) => s.browserUrl)
  const browserSeq = usePanel((s) => s.browserSeq)
  const setBrowserUrl = usePanel((s) => s.setBrowserUrl)
  const [address, setAddress] = useState(storedUrl)
  const [view, setView] = useState<View>({ status: 'empty' })
  const [probeError, setProbeError] = useState<DisplayError | null>(null)
  const [reloadKey, setReloadKey] = useState(0)
  const requestID = useRef(0)
  const initialUrl = useRef(storedUrl)
  const seenSeq = useRef(browserSeq)

  const navigate = useCallback(async (raw: string, persist: boolean) => {
    const value = raw.trim()
    if (!value) return
    if (persist) setBrowserUrl(value)
    const target = resolveBrowserTarget(value, root)
    if (!target || target.kind === 'invalid') {
      requestID.current++
      setProbeError(null)
      setView({ status: 'error', reason: 'invalid', url: value })
      return
    }
    if (target.kind === 'local') {
      requestID.current++
      setProbeError(null)
      setView({ status: 'ready', kind: 'local', src: target.src, url: target.src })
      setReloadKey((key) => key + 1)
      return
    }
    const id = ++requestID.current
    setProbeError(null)
    setView({ status: 'checking', url: target.url })
    try {
      const probe = await api.browser.probe(target.url, window.location.origin)
      if (id !== requestID.current) return
      if (probe.embeddable) {
        setView({ status: 'ready', kind: 'remote', src: probe.url, url: probe.url })
        setReloadKey((key) => key + 1)
      } else {
        setView({ status: 'error', reason: asReason(probe.reason), url: probe.url || target.url })
      }
    } catch (problem) {
      if (id !== requestID.current) return
      setProbeError(problem instanceof Error ? problem : String(problem))
      setView({ status: 'error', reason: 'probe_failed', url: target.url })
    }
  }, [root, setBrowserUrl])

  useEffect(() => {
    const request = requestID
    if (initialUrl.current) void navigate(initialUrl.current, false)
    return () => {
      request.current++
    }
  }, [navigate])

  useEffect(() => {
    if (browserSeq === seenSeq.current) return
    seenSeq.current = browserSeq
    setAddress(storedUrl)
    void navigate(storedUrl, false)
  }, [browserSeq, storedUrl, navigate])

  function reload() {
    if (view.status === 'ready') setReloadKey((key) => key + 1)
    else if (view.status === 'error') void navigate(address, true)
  }

  const currentUrl = view.status === 'ready' || view.status === 'error'
    ? view.url
    : view.status === 'checking' ? view.url : ''
  const canOpenNewTab = view.status === 'ready' || (view.status === 'error' && view.reason !== 'invalid')

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-10 shrink-0 items-center gap-1 border-b border-rule/70 px-2">
        <form
          className="flex min-w-0 flex-1 items-center gap-1"
          onSubmit={(event) => {
            event.preventDefault()
            setAddress(address.trim())
            void navigate(address, true)
          }}
        >
          <Input
            aria-label={t('browserAddress')}
            placeholder={t('browserPlaceholder')}
            value={address}
            spellCheck={false}
            onChange={(event) => setAddress(event.target.value)}
            className="h-7 min-w-0 flex-1 font-mono text-[11px]"
          />
          <Button
            type="submit"
            size="sm"
            variant="quiet"
            className="h-7 px-1.5"
            title={t('browserOpen')}
            aria-label={t('browserOpen')}
            disabled={!address.trim()}
          >
            <ArrowRight size={14} />
          </Button>
        </form>
        <Button
          size="icon"
          variant="quiet"
          className="h-6 w-6"
          title={t('browserReload')}
          aria-label={t('browserReload')}
          disabled={!address.trim()}
          onClick={reload}
        >
          <RefreshCw size={14} />
        </Button>
        {canOpenNewTab ? (
          <a
            href={currentUrl}
            target="_blank"
            rel="noreferrer"
            title={t('browserOpenNewTab')}
            aria-label={t('browserOpenNewTab')}
            className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-md text-ink-soft transition-colors hover:bg-rule/70 hover:text-ink"
          >
            <ExternalLink size={14} />
          </a>
        ) : (
          <span
            aria-hidden="true"
            className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-md text-ink-soft opacity-40"
          >
            <ExternalLink size={14} />
          </span>
        )}
      </div>

      <div className="relative min-h-0 flex-1 bg-surface">
        {view.status === 'empty' && (
          <div className="flex h-full flex-col items-center justify-center gap-2 px-6 text-center">
            <Globe size={26} strokeWidth={1.3} className="text-ink-faint" />
            <p className="text-[13px] text-ink-soft">{t('browserEmpty')}</p>
            <p className="max-w-xs text-xs leading-relaxed text-ink-faint">{t('browserEmptyHint')}</p>
          </div>
        )}
        {view.status === 'checking' && (
          <div className="flex h-full flex-col items-center justify-center gap-2 px-6 text-center">
            <LoaderCircle size={20} className="animate-spin text-ink-faint" />
            <p className="text-xs text-ink-soft">{t('browserChecking')}</p>
            <p className="max-w-full break-all font-mono text-[10px] text-ink-faint">{view.url}</p>
          </div>
        )}
        {view.status === 'error' && (
          <div className="flex h-full flex-col items-center justify-center gap-2.5 px-5 text-center">
            <Globe size={26} strokeWidth={1.3} className="text-ink-faint" />
            <p className="text-[13px] font-medium">{t('browserErrorTitle')}</p>
            <p className="max-w-xs text-xs leading-relaxed text-ink-soft">
              {view.reason === 'probe_failed' && probeError ? formatError(probeError) : t(reasonKey(view.reason))}
            </p>
            {view.reason !== 'invalid' && view.url && (
              <p className="max-w-full break-all font-mono text-[10px] text-ink-faint">{view.url}</p>
            )}
            {view.reason !== 'invalid' && view.url && (
              <a
                href={view.url}
                target="_blank"
                rel="noreferrer"
                className="mt-1 inline-flex h-7 items-center gap-1.5 rounded-lg border border-rule bg-surface px-2 text-xs text-ink transition-colors hover:bg-sunken"
              >
                <ExternalLink size={13} />
                {t('browserOpenNewTab')}
              </a>
            )}
          </div>
        )}
        {view.status === 'ready' && (
          <iframe
            key={`${view.src}:${reloadKey}`}
            src={view.src}
            title={t('browserFrame')}
            className="h-full w-full border-0 bg-white"
            sandbox={view.kind === 'local' ? 'allow-scripts allow-forms allow-modals allow-popups allow-downloads' : undefined}
          />
        )}
      </div>
    </div>
  )
}