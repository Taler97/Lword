import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useState,
  type ReactNode,
} from 'react';
import type { LoginData } from './types';

export const SESSION_TOKEN_KEY = 'retain_reader.access_token';
export const SESSION_USER_KEY = 'retain_reader.user';

export interface SessionUser {
  user_id: string;
  email?: string;
  nickname?: string | null;
}

export interface SessionValue {
  token: string | null;
  user: SessionUser | null;
  signIn: (session: LoginData) => void;
  signOut: () => void;
}

const SessionContext = createContext<SessionValue | null>(null);

function readStoredUser(storage: Storage): SessionUser | null {
  try {
    const raw = storage.getItem(SESSION_USER_KEY);
    return raw ? (JSON.parse(raw) as SessionUser) : null;
  } catch {
    return null;
  }
}

export function SessionProvider({
  children,
  storage = window.sessionStorage,
}: {
  children: ReactNode;
  storage?: Storage;
}) {
  const [token, setToken] = useState<string | null>(() => storage.getItem(SESSION_TOKEN_KEY));
  const [user, setUser] = useState<SessionUser | null>(() => readStoredUser(storage));

  const signIn = useCallback(
    (session: LoginData) => {
      storage.setItem(SESSION_TOKEN_KEY, session.access_token);
      if (session.user) {
        const nextUser: SessionUser = {
          user_id: session.user.user_id,
          email: session.user.email,
          nickname: session.user.nickname,
        };
        storage.setItem(SESSION_USER_KEY, JSON.stringify(nextUser));
        setUser(nextUser);
      }
      setToken(session.access_token);
    },
    [storage],
  );

  const signOut = useCallback(() => {
    storage.removeItem(SESSION_TOKEN_KEY);
    storage.removeItem(SESSION_USER_KEY);
    setToken(null);
    setUser(null);
  }, [storage]);

  const value = useMemo<SessionValue>(
    () => ({ token, user, signIn, signOut }),
    [token, user, signIn, signOut],
  );

  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>;
}

export function useSession(): SessionValue {
  const context = useContext(SessionContext);
  if (!context) {
    throw new Error('useSession 必须在 SessionProvider 内使用');
  }
  return context;
}
