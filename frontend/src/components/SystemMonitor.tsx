import { Cpu, LoaderCircle, MemoryStick, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { asDisplayError, type DisplayError } from '@/i18n/core'
import { useI18n } from '@/i18n'
import { api } from '@/lib/api'
import type { SystemInfo } from '@/lib/protocol'
import { useEscape } from '@/lib/useEscape'
import { cn, shortenPath } from '@/lib/utils'
import { InlineError } from './InlineError'
import { Button } from './ui/button'

const POLL_MS = 2000
const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < BYTE_UNITS.length - 1) {
    value /= 1024
    unit++
  }
  const digits = unit === 0 ? 0 : value >= 100 ? 0 : value >= 10 ? 1 : 2
  return `${value.toFixed(digits)} ${BYTE_UNITS[unit]}`
}

function formatUptime(seconds: number): string {
  const total = Math.max(0, Math.floor(seconds))
  const days = Math.floor(total / 86400)
  const hours = Math.floor((total % 86400) / 3600)
  const minutes = Math.floor((total % 3600) / 60)
  if (days > 0) return `${days}d ${hours}h ${minutes}m`
  if (hours > 0) return `${hours}h ${minutes}m`
  return `${minutes}m`
}

function clampPercent(value: number): number {
  if (!Number.isFinite(value)) return 0
  return Math.max(0, Math.min(100, value))
}

function memoryPercent(memory: SystemInfo['memory']): number {
  return memory.total_bytes > 0 ? clampPercent((memory.used_bytes / memory.total_bytes) * 100) : 0
}

function meterColor(percent: number): string {
  if (percent >= 90) return 'bg-failed'
  if (percent >= 75) return 'bg-waiting'
  return 'bg-running'
}

function PanelSection({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-2">
      <h3 className="text-[11px] font-medium tracking-[0.12em] text-ink-faint uppercase">{title}</h3>
      {children}
    </section>
  )
}

function InfoRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-baseline justify-between gap-4 text-[13px]">
      <span className="shrink-0 text-ink-faint">{label}</span>
      <span className="min-w-0 break-words text-right">{value || '—'}</span>
    </div>
  )
}

function Meter({ percent }: { percent: number }) {
  const value = clampPercent(percent)
  return (
    <div className="h-1.5 overflow-hidden rounded-full bg-sunken">
      <div
        className={cn('h-full rounded-full transition-[width] duration-300', meterColor(value))}
        style={{ width: `${value}%` }}
      />
    </div>
  )
}

/** Fixed top-right machine monitor: CPU and memory percentages at a glance,
 *  with the full OS, CPU, memory, disk and GPU report one click away. */
export function SystemMonitor() {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const [info, setInfo] = useState<SystemInfo | null>(null)
  const [error, setError] = useState<DisplayError | null>(null)
  const requestID = useRef(0)
  const root = useRef<HTMLDivElement>(null)

  const load = useCallback(() => {
    const id = ++requestID.current
    api.system().then(
      (snapshot) => {
        if (id !== requestID.current) return
        setInfo(snapshot)
        setError(null)
      },
      (problem) => {
        if (id !== requestID.current) return
        setError(asDisplayError(problem, 'error.internal'))
      },
    )
  }, [])

  useEffect(() => {
    load()
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') load()
    }, POLL_MS)
    return () => window.clearInterval(timer)
  }, [load])

  useEffect(() => {
    if (!open) return
    const away = (event: PointerEvent) => {
      if (!root.current?.contains(event.target as Node)) setOpen(false)
    }
    document.addEventListener('pointerdown', away)
    return () => document.removeEventListener('pointerdown', away)
  }, [open])

  const close = useCallback(() => setOpen(false), [])
  useEscape(close)

  const cpu = info ? clampPercent(info.cpu.usage_percent) : null
  const memory = info ? memoryPercent(info.memory) : null
  const cpuText = cpu === null ? '—' : `${Math.round(cpu)}%`
  const memoryText = memory === null ? '—' : `${Math.round(memory)}%`
  const summary = t('sys.toggle', { cpu: cpuText, mem: memoryText })

  return (
    <div ref={root} className="relative z-10 hidden sm:inline-flex">
      <button
        type="button"
        onClick={() => {
          if (open) return setOpen(false)
          load()
          setOpen(true)
        }}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={summary}
        title={summary}
        className={cn(
          'flex h-8 items-center gap-2.5 rounded-full bg-paper px-3 text-xs text-ink-soft transition-colors hover:bg-sunken hover:text-ink',
          open && 'bg-sunken text-ink',
        )}
      >
        <span className="flex items-center gap-1 whitespace-nowrap">
          <Cpu size={14} strokeWidth={1.7} aria-hidden="true" className="shrink-0 text-ink-faint" />
          <span className="font-mono tabular-nums text-ink">{cpuText}</span>
        </span>
        <span className="flex items-center gap-1 whitespace-nowrap">
          <MemoryStick size={14} strokeWidth={1.7} aria-hidden="true" className="shrink-0 text-ink-faint" />
          <span className="font-mono tabular-nums text-ink">{memoryText}</span>
        </span>
      </button>

      {open && (
        <div
          role="dialog"
          aria-label={t('system')}
          className="absolute right-0 top-full z-30 mt-2 flex max-h-[min(36rem,calc(100dvh-6rem))] w-[min(23rem,calc(100vw-2rem))] flex-col overflow-hidden rounded-2xl border border-rule bg-surface shadow-[0_20px_60px_-20px_rgba(0,0,0,0.26)]"
        >
          <div className="flex h-11 shrink-0 items-center justify-between gap-2 border-b border-rule/60 px-4">
            <span className="text-[11px] text-ink-faint">{t('sys.autoRefresh')}</span>
            <Button
              size="iconSm"
              variant="quiet"
              className="hover:bg-rule/70"
              title={t('sys.refresh')}
              aria-label={t('sys.refresh')}
              onClick={() => load()}
            >
              <RefreshCw size={14} />
            </Button>
          </div>
          {error && <InlineError error={error} onDismiss={() => setError(null)} />}
          {!info ? (
            <div className="flex h-40 shrink-0 items-center justify-center gap-2 text-xs text-ink-faint">
              {!error && <LoaderCircle size={15} className="animate-spin" />}
              {!error && t('loading')}
            </div>
          ) : (
            <div className="min-h-0 flex-1 space-y-6 overflow-auto px-4 py-4">
              <PanelSection title={t('system')}>
                <div className="space-y-1">
                  <InfoRow label={t('sys.hostname')} value={info.host.hostname} />
                  <InfoRow label={t('sys.os')} value={[info.host.os, info.host.version].filter(Boolean).join(' ')} />
                  <InfoRow label={t('sys.kernel')} value={info.host.kernel} />
                  <InfoRow label={t('sys.arch')} value={info.host.arch} />
                  <InfoRow label={t('sys.uptime')} value={formatUptime(info.host.uptime_seconds)} />
                </div>
              </PanelSection>

              <PanelSection title="CPU">
                <div className="space-y-1.5">
                  <div className="flex items-baseline justify-between gap-3">
                    <span className="min-w-0 truncate text-[13px]">{info.cpu.model || '—'}</span>
                    <span className="shrink-0 font-mono text-[13px]">{info.cpu.usage_percent.toFixed(1)}%</span>
                  </div>
                  <Meter percent={info.cpu.usage_percent} />
                  <p className="text-xs text-ink-faint">
                    {info.cpu.physical_cores > 0
                      ? t('sys.cores', { physical: info.cpu.physical_cores, logical: info.cpu.logical_cores })
                      : t('sys.threads', { count: info.cpu.logical_cores })}
                  </p>
                  {info.cpu.per_core.length > 0 && (
                    <div className="flex h-7 items-end gap-0.5 pt-1" aria-label={t('sys.perCore')}>
                      {info.cpu.per_core.map((value, index) => {
                        const percent = clampPercent(value)
                        return (
                          <div
                            key={index}
                            title={t('sys.cpuCore', { index: index + 1, percent: value.toFixed(1) })}
                            className="flex h-full min-w-0 flex-1 items-end overflow-hidden rounded-[2px] bg-sunken"
                          >
                            <div
                              className={cn('w-full rounded-[2px] transition-[height] duration-300', meterColor(percent))}
                              style={{ height: `${percent}%` }}
                            />
                          </div>
                        )
                      })}
                    </div>
                  )}
                </div>
              </PanelSection>

              <PanelSection title={t('sys.memory')}>
                <div className="space-y-1.5">
                  <div className="flex items-baseline justify-between gap-3 text-[13px]">
                    <span>{t('sys.memoryUsed', { used: formatBytes(info.memory.used_bytes), total: formatBytes(info.memory.total_bytes) })}</span>
                    <span className="shrink-0 font-mono text-[13px]">{memoryPercent(info.memory).toFixed(1)}%</span>
                  </div>
                  <Meter percent={memoryPercent(info.memory)} />
                  <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5 text-xs text-ink-faint">
                    <span>{t('sys.available', { size: formatBytes(info.memory.available_bytes) })}</span>
                    {info.memory.swap_total_bytes > 0 && (
                      <span>
                        {t('sys.swap', { used: formatBytes(info.memory.swap_used_bytes), total: formatBytes(info.memory.swap_total_bytes) })}
                      </span>
                    )}
                  </div>
                </div>
              </PanelSection>

              <PanelSection title={t('sys.disks')}>
                {info.disks.length === 0 ? (
                  <p className="text-xs text-ink-faint">{t('sys.noDisks')}</p>
                ) : (
                  <div className="space-y-3.5">
                    {info.disks.map((disk) => (
                      <div key={disk.mount} className="space-y-1.5">
                        <div className="flex items-start justify-between gap-3">
                          <div className="min-w-0">
                            <div className="truncate font-mono text-[12px]" title={disk.mount}>{shortenPath(disk.mount, 34)}</div>
                            <div className="truncate text-[11px] text-ink-faint" title={disk.device}>
                              {disk.device} · {disk.filesystem}
                            </div>
                          </div>
                          <span className="shrink-0 pt-0.5 font-mono text-[12px]">{disk.used_percent.toFixed(1)}%</span>
                        </div>
                        <Meter percent={disk.used_percent} />
                        <div className="flex items-baseline justify-between gap-3 text-xs text-ink-faint">
                          <span>{formatBytes(disk.used_bytes)} / {formatBytes(disk.total_bytes)}</span>
                          <span>{t('sys.diskFree', { size: formatBytes(disk.free_bytes) })}</span>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </PanelSection>

              <PanelSection title={t('sys.gpus')}>
                {info.gpus.length === 0 ? (
                  <p className="text-xs text-ink-faint">{t('sys.noGpus')}</p>
                ) : (
                  <div className="space-y-2">
                    {info.gpus.map((gpu, index) => (
                      <div key={`${gpu.name}:${index}`} className="space-y-1 rounded-xl border border-rule/70 bg-paper px-3 py-2">
                        <div className="text-[13px] font-medium">{gpu.name}</div>
                        <div className="flex flex-wrap gap-x-3 gap-y-0.5 text-xs text-ink-faint">
                          {gpu.vendor && <span>{gpu.vendor}</span>}
                          {gpu.cores ? <span>{t('sys.gpuCores', { count: gpu.cores })}</span> : null}
                          {gpu.memory_total_bytes ? <span>{t('sys.vram', { size: formatBytes(gpu.memory_total_bytes) })}</span> : null}
                          {gpu.driver && <span>{t('sys.driver', { version: gpu.driver })}</span>}
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </PanelSection>
            </div>
          )}
        </div>
      )}
    </div>
  )
}