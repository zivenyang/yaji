import { useCallback, useEffect, useRef, useState } from 'react'
import { toApiError, type ApiError } from './api'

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
  type State = { key: string; data: T | null; error: ApiError | null; loading: boolean }
  const [state, setState] = useState<State>({ key: keyText, data: null, error: null, loading: true })
  const [tick, setTick] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    setState((previous) => ({
      key: keyText,
      data: previous.key === keyText ? previous.data : null,
      error: null,
      loading: true,
    }))
    loaderRef
      .current(controller.signal)
      .then((data) => {
        if (!controller.signal.aborted) setState({ key: keyText, data, error: null, loading: false })
      })
      .catch((cause: unknown) => {
        if (controller.signal.aborted) return
        setState((previous) => ({ ...previous, error: toApiError(cause), loading: false }))
      })
    return () => controller.abort()
  }, [keyText, tick])

  const reload = useCallback(() => setTick((value) => value + 1), [])
  const setData = useCallback(
    (updater: T | ((current: T) => T)) => {
      setState((current) => {
        if (current.key !== keyText || current.data === null) return current
        const data = typeof updater === 'function' ? (updater as (value: T) => T)(current.data) : updater
        return { ...current, data }
      })
    },
    [keyText],
  )

  // Effects run after paint. Never render the previous viewer or version in
  // that first frame, or let an older action overwrite the current result.
  if (state.key !== keyText) return { data: null, error: null, loading: true, reload, setData }
  return { data: state.data, error: state.error, loading: state.loading, reload, setData }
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
  const run = useCallback(async <T>(operation: () => Promise<T>, success?: string | ((result: T) => string)) => {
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
