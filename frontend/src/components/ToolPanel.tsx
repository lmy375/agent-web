import type { CSSProperties } from 'react'
import { Files, Gauge, Globe, PanelRightClose, SquareTerminal } from 'lucide-react'
import { useI18n } from '@/i18n'
import { cn } from '@/lib/utils'
import { PANEL_WIDTH, usePanel, type PanelTab } from '@/store/panel'
import { BrowserView } from './BrowserView'
import { FileBrowser } from './FileBrowser'
import { SidebarResizer } from './SidebarResizer'
import { SystemView } from './SystemView'
import { TerminalView } from './TerminalView'
import { Button } from './ui/button'

/** The right-hand workspace panel: a file browser, a shell, an iframe browser
 *  and a live machine dashboard. */
export function ToolPanel({ root }: { root: string | null }) {
  const { t } = useI18n()
  const { open, tab, width, setTab, setOpen, setWidth, commitWidth } = usePanel()
  if (!open) return null
  const tabs: { id: PanelTab; label: string; icon: typeof Files }[] = [
    { id: 'files', label: t('files'), icon: Files },
    { id: 'terminal', label: t('terminal'), icon: SquareTerminal },
    { id: 'browser', label: t('browser'), icon: Globe },
    { id: 'system', label: t('system'), icon: Gauge },
  ]

  return (
    <aside
      style={{ '--panel-width': `${width}px` } as CSSProperties}
      className="fixed inset-y-0 right-0 z-20 flex w-full max-w-[28rem] shrink-0 flex-col border-l border-rule/70 bg-paper shadow-xl xl:relative xl:inset-auto xl:z-auto xl:w-(--panel-width) xl:max-w-[45vw] xl:shadow-none"
    >
      <header className="flex h-16 shrink-0 items-center gap-1 border-b border-rule/70 px-2">
        <div role="tablist" className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto">
          {tabs.map(({ id, label, icon: Icon }) => (
            <button
              key={id}
              type="button"
              role="tab"
              aria-selected={tab === id}
              onClick={() => setTab(id)}
              className={cn(
                'flex h-8 shrink-0 items-center gap-1.5 rounded-lg px-2.5 text-[13px] transition-colors',
                tab === id ? 'bg-sunken text-ink' : 'text-ink-soft hover:bg-sunken/60 hover:text-ink',
              )}
            >
              <Icon size={15} strokeWidth={1.6} />
              {label}
            </button>
          ))}
        </div>
        <Button size="icon" variant="quiet" onClick={() => setOpen(false)} aria-label={t('closePanel')} title={t('closePanel')}>
          <PanelRightClose size={18} strokeWidth={1.5} />
        </Button>
      </header>
      <div className="relative min-h-0 flex-1">
        <div role="tabpanel" aria-label={t('files')} className={cn('absolute inset-0', tab !== 'files' && 'hidden')}>
          {root && <FileBrowser key={root} root={root} />}
        </div>
        <div role="tabpanel" aria-label={t('terminal')} className={cn('absolute inset-0', tab !== 'terminal' && 'hidden')}>
          {root && <TerminalView key={root} root={root} active={tab === 'terminal'} />}
        </div>
        <div role="tabpanel" aria-label={t('browser')} className={cn('absolute inset-0', tab !== 'browser' && 'hidden')}>
          {root && <BrowserView key={root} root={root} />}
        </div>
        <div role="tabpanel" aria-label={t('system')} className={cn('absolute inset-0', tab !== 'system' && 'hidden')}>
          <SystemView active={tab === 'system'} />
        </div>
      </div>
      <SidebarResizer
        edge="left"
        metrics={PANEL_WIDTH}
        width={width}
        onResize={setWidth}
        onCommit={commitWidth}
        className="hidden xl:block"
      />
    </aside>
  )
}