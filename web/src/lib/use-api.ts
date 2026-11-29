import { useCallback, useEffect, useRef, useState } from 'react'
import { isAbortError, toApiError, type ApiError } from './api'

export type QueryResult<T> = {
  data: T | null
  error: ApiError | null
  loading: boolean
  reload: () => void
  setData: (updater: T | ((current: T) => T)) => void
}

/**
 * Small dependency-free data hook. The key controls refetching; the loader is
 * always read from a ref so inline closures do not restart the request.
 */
export function useApiQuery<T>(key: readonly unknown[], loader: (signal: AbortSignal) => Promise<T>): QueryResult<T> {
  const keyText = JSON.stringify(key)
  const loaderRef = useRef(loader)
  loaderRef.current = loader
  const lastKey = useRef<string | null>(null)
  const [data, setDataState] = useState<T | null>(null)
  const [error, setError] = useState<ApiError | null>(null)
  const [loading, setLoading] = useState(true)
  const [tick, setTick] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    let active = true
    if (lastKey.current !== keyText) {
      lastKey.current = keyText
      setDataState(null)
    }
    setLoading(true)
    setError(null)
    loaderRef.current(controller.signal).then(result => {
      if (!active) return
      setDataState(result)
      setLoading(false)
    }).catch((cause: unknown) => {
      if (!active || isAbortError(cause)) return
      setError(toApiError(cause))
      setLoading(false)
    })
    return () => {
      active = false
      controller.abort()
    }
  }, [keyText, tick])

  const reload = useCallback(() => setTick(value => value + 1), [])
  const setData = useCallback((updater: T | ((current: T) => T)) => {
    setDataState(current => {
      if (current === null) return current
      return typeof updater === 'function' ? (updater as (value: T) => T)(current) : updater
    })
  }, [])

  return { data, error, loading, reload, setData }
}

export type ActionState = {
  pending: boolean
  error: ApiError | null
  message: string | null
  setMessage: (message: string | null) => void
  reset: () => void
  run: <T>(operation: () => Promise<T>, success?: string | ((result: T) => string)) => Promise<T | undefined>
}

/** Uniform pending/error/success state for real API writes. */
export function useAction(): ActionState {
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<ApiError | null>(null)
  const [message, setMessage] = useState<string | null>(null)
  const run = useCallback(async <T,>(operation: () => Promise<T>, success?: string | ((result: T) => string)) => {
    setPending(true)
    setError(null)
    setMessage(null)
    try {
      const result = await operation()
      if (success !== undefined) setMessage(typeof success === 'function' ? success(result) : success)
      return result
    } catch (cause) {
      setError(toApiError(cause))
      return undefined
    } finally {
      setPending(false)
    }
  }, [])
  const reset = useCallback(() => {
    setError(null)
    setMessage(null)
  }, [])
  return { pending, error, message, setMessage, reset, run }
}
