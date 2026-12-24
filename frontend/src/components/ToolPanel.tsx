import type { CSSProperties } from 'react'
import { Files, Globe, PanelRightClose, SquareTerminal } from 'lucide-react'
import { useI18n } from '@/i18n'
import { cn } from '@/lib/utils'
import { PANEL_WIDTH, usePanel, type PanelTab } from '@/store/panel'
import { BrowserView } from './BrowserView'
import { FileBrowser } from './FileBrowser'
import { SidebarResizer } from './SidebarResizer'
import { TerminalView } from './TerminalView'
import { Button } from './ui/button'

/** The right-hand workspace panel: a file browser, a shell and an iframe
 *  browser, all rooted at the active thread's directory (or the workspace root
 *  outside a thread). */
export function ToolPanel({ root }: { root: string | null }) {
  const { t } = useI18n()
  const { open, tab, width, setTab, setOpen, setWidth, commitWidth } = usePanel()
  if (!open) return null
  const tabs: { id: PanelTab; label: string; icon: typeof Files }[] = [
    { id: 'files', label: t('files'), icon: Files },
    { id: 'terminal', label: t('terminal'), icon: SquareTerminal },
    { id: 'browser', label: t('browser'), icon: Globe },
  ]

  return (
    <aside
      style={{ '--panel-width': `${width}px` } as CSSProperties}
      className="fixed inset-y-0 right-0 z-20 flex w-full max-w-[28rem] shrink-0 flex-col border-l border-rule/60 bg-paper shadow-xl xl:relative xl:inset-auto xl:z-auto xl:w-(--panel-width) xl:max-w-[45vw] xl:shadow-none"
    >
      <header className="flex h-14 shrink-0 items-center gap-2 border-b border-rule/60 px-3">
        <div role="tablist" className="flex min-w-0 flex-1 items-center gap-0.5 overflow-x-auto rounded-full bg-sunken/70 p-1">
          {tabs.map(({ id, label, icon: Icon }) => (
            <button
              key={id}
              type="button"
              role="tab"
              aria-selected={tab === id}
              onClick={() => setTab(id)}
              className={cn(
                'flex h-7 shrink-0 items-center gap-1.5 rounded-full px-3 text-xs transition-colors',
                tab === id ? 'bg-surface text-ink shadow-[0_1px_2px_rgba(0,0,0,0.08)]' : 'text-ink-soft hover:text-ink',
              )}
            >
              <Icon size={14} strokeWidth={1.7} />
              {label}
            </button>
          ))}
        </div>
        <Button size="icon" variant="quiet" className="h-8 w-8" onClick={() => setOpen(false)} aria-label={t('closePanel')} title={t('closePanel')}>
          <PanelRightClose size={17} strokeWidth={1.6} />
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