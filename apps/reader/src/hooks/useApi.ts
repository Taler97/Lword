import { useCallback, useMemo } from 'react';
import { apiFetch, type ApiOptions } from '../api';
import { useSession } from '../session';

export type ReaderApiOptions = Omit<ApiOptions, 'token' | 'onUnauthorized' | 'method' | 'body'>;

/**
 * The only authenticated fetch path used by reader screens. Every request gets
 * the current in-memory/sessionStorage token and the same 401 sign-out handler.
 */
export function useApi() {
  const { token, signOut } = useSession();

  const request = useCallback(
    <T,>(path: string, options: ApiOptions = {}): Promise<T> =>
      apiFetch<T>(path, {
        ...options,
        token,
        onUnauthorized: () => signOut(),
      }),
    [token, signOut],
  );

  return useMemo(
    () => ({
      get: <T,>(path: string, options?: ReaderApiOptions) =>
        request<T>(path, { ...options, method: 'GET' }),
      post: <T,>(path: string, body?: unknown, options?: ReaderApiOptions) =>
        request<T>(path, { ...options, method: 'POST', body }),
      put: <T,>(path: string, body?: unknown, options?: ReaderApiOptions) =>
        request<T>(path, { ...options, method: 'PUT', body }),
      del: <T,>(path: string, options?: ReaderApiOptions) =>
        request<T>(path, { ...options, method: 'DELETE' }),
    }),
    [request],
  );
}
