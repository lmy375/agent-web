import { useLayoutEffect, useRef, useState } from 'react'
import { shortenPath, shortenPathByWidth } from '@/lib/utils'

/** Fits a filesystem path into a definite-width box by keeping the leading
 *  directory and as many trailing segments as the measured width allows. The
 *  full path stays in the hover title. */
export function PathText({ path, className, title }: { path: string; className?: string; title?: string }) {
  const ref = useRef<HTMLSpanElement>(null)
  const [text, setText] = useState(path)

  useLayoutEffect(() => {
    const element = ref.current
    if (!element) return
    const context = document.createElement('canvas').getContext('2d')
    const fit = () => {
      const width = element.getBoundingClientRect().width
      if (width <= 0) return
      if (!context) {
        setText(shortenPath(path, Math.max(8, Math.floor(width / 7))))
        return
      }
      const style = getComputedStyle(element)
      context.font = `${style.fontStyle} ${style.fontWeight} ${style.fontSize} ${style.fontFamily}`
      setText(shortenPathByWidth(path, width, (value) => context.measureText(value).width))
    }
    fit()
    const observer = new ResizeObserver(fit)
    observer.observe(element)
    return () => observer.disconnect()
  }, [path])

  return <span ref={ref} className={className} title={title ?? path}>{text}</span>
}