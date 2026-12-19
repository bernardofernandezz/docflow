import { useCallback, useEffect, useRef, useState, type RefObject } from 'react'
import { errorMessage } from './format'

/** Fetches with loading and error state. Re-runs when `key` changes and every `pollMs`. */
export function useLoad<T>(fn: () => Promise<T>, key: string, pollMs?: number | false) {
  const [data, setData] = useState<T>()
  const [error, setError] = useState<string>()
  const [loading, setLoading] = useState(true)
  const latestFn = useRef(fn)
  useEffect(() => {
    latestFn.current = fn
  })

  const reload = useCallback(async () => {
    try {
      setData(await latestFn.current())
      setError(undefined)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    reload()
  }, [key, reload])

  useEffect(() => {
    if (!pollMs) return
    const timer = setInterval(reload, pollMs)
    return () => clearInterval(timer)
  }, [pollMs, reload])

  return { data, error, loading, reload }
}

/** Calls `onEscape` when the Escape key is pressed, while `active`. */
export function useEscape(onEscape: () => void, active = true) {
  useEffect(() => {
    if (!active) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onEscape()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onEscape, active])
}

/** Closes a popup on Escape or on a click outside `ref`, while `open`. */
export function useDismiss(ref: RefObject<HTMLElement | null>, open: boolean, close: () => void) {
  useEscape(close, open)
  useEffect(() => {
    if (!open) return
    const onClick = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) close()
    }
    window.addEventListener('mousedown', onClick)
    return () => window.removeEventListener('mousedown', onClick)
  }, [ref, open, close])
}
