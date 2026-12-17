import { storage } from './utils'

export interface ResizeMetrics {
  min: number
  max: number
  default: number
  step: number
}

/** Round and keep a width inside the bounds its panel allows. */
export function clampWidth(metrics: ResizeMetrics, width: number): number {
  return Math.round(Math.min(Math.max(width, metrics.min), metrics.max))
}

/** Read a saved width, falling back to the default when nothing valid is stored. */
export function storedWidth(key: string, metrics: ResizeMetrics): number {
  const saved = Number(storage.get(key))
  return clampWidth(metrics, saved > 0 ? saved : metrics.default)
}
