import ReactMarkdown, { type Components } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { usePanel } from '@/store/panel'
import type { ComponentProps } from 'react'

const components: Components = {
  a: MarkdownLink,
}

export function Markdown({ children }: { children: string }) {
  return (
    <div className="prose-agent">
      <ReactMarkdown remarkPlugins={[remarkGfm]} components={components}>{children}</ReactMarkdown>
    </div>
  )
}

function MarkdownLink({
  href,
  children,
  node: _node,
  ...props
}: ComponentProps<'a'> & { node?: unknown }) {
  const openBrowser = usePanel((state) => state.openBrowser)
  const url = href ?? ''
  const keepsCurrentPage = url.startsWith('#') || /^(?:mailto|tel):/i.test(url)

  return (
    <span className="group/link relative inline">
      <a
        {...props}
        href={href}
        rel="noreferrer"
        onClick={(event) => {
          if (!url || keepsCurrentPage) return
          event.preventDefault()
          openBrowser(url)
        }}
      >
        {children}
      </a>
      {url && (
        <span
          role="tooltip"
          className="pointer-events-none absolute bottom-full left-0 z-30 mb-1.5 hidden w-max max-w-[min(24rem,70vw)] whitespace-normal break-all rounded-xl border border-rule bg-surface px-3 py-2 text-[11px] font-normal leading-relaxed tracking-normal text-ink-soft shadow-[0_12px_36px_-12px_rgba(0,0,0,0.22)] group-focus-within/link:block group-hover/link:block"
        >
          {url}
        </span>
      )}
    </span>
  )
}