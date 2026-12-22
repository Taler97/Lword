import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type AnchorHTMLAttributes,
  type MouseEvent,
  type ReactNode,
} from 'react';

export interface RouteLocation {
  pathname: string;
  search: string;
  hash: string;
}

export interface RouterValue {
  location: RouteLocation;
  navigate: (to: string, options?: { replace?: boolean }) => void;
}

const RouterContext = createContext<RouterValue | null>(null);

function readLocation(): RouteLocation {
  return {
    pathname: window.location.pathname,
    search: window.location.search,
    hash: window.location.hash,
  };
}

export function RouterProvider({ children }: { children: ReactNode }) {
  const [location, setLocation] = useState<RouteLocation>(readLocation);

  useEffect(() => {
    const onPopState = () => setLocation(readLocation());
    window.addEventListener('popstate', onPopState);
    return () => window.removeEventListener('popstate', onPopState);
  }, []);

  const navigate = useCallback((to: string, options?: { replace?: boolean }) => {
    const url = new URL(to, window.location.href);
    if (url.origin !== window.location.origin) {
      window.location.assign(url.href);
      return;
    }
    if (options?.replace) {
      window.history.replaceState(null, '', url.href);
    } else {
      window.history.pushState(null, '', url.href);
    }
    setLocation(readLocation());
  }, []);

  const value = useMemo(() => ({ location, navigate }), [location, navigate]);
  return <RouterContext.Provider value={value}>{children}</RouterContext.Provider>;
}

export function useRouter(): RouterValue {
  const context = useContext(RouterContext);
  if (!context) throw new Error('useRouter 必须在 RouterProvider 内使用');
  return context;
}

type LinkProps = Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href'> & { to: string };

/** A real anchor that upgrades ordinary left-clicks to History API navigation. */
export function Link({ to, onClick, target, ...rest }: LinkProps) {
  const { navigate } = useRouter();
  const handleClick = (event: MouseEvent<HTMLAnchorElement>) => {
    onClick?.(event);
    if (
      event.defaultPrevented ||
      event.button !== 0 ||
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey ||
      event.altKey ||
      (target && target !== '_self')
    ) {
      return;
    }
    const url = new URL(to, window.location.href);
    if (url.origin !== window.location.origin) return;
    event.preventDefault();
    navigate(url.pathname + url.search + url.hash);
  };
  return <a href={to} target={target} onClick={handleClick} {...rest} />;
}

export const ARTICLE_ONLY_VIEW = 'article';

export type ParsedRoute =
  | { name: 'list' }
  | { name: 'article'; articleUid: string }
  | { name: 'articleOnly'; articleUid: string }
  | { name: 'login' }
  | { name: 'notFound' };

export function parseRoute(pathname: string, search = ''): ParsedRoute {
  const clean = pathname.replace(/\/+$/, '') || '/';
  if (clean === '/reader' || clean === '/reader/index.html') return { name: 'list' };
  if (clean === '/reader/login') return { name: 'login' };
  const match = /^\/reader\/articles\/([^/]+)$/.exec(clean);
  if (match) {
    try {
      const articleUid = decodeURIComponent(match[1]);
      return new URLSearchParams(search).get('view') === ARTICLE_ONLY_VIEW
        ? { name: 'articleOnly', articleUid }
        : { name: 'article', articleUid };
    } catch {
      return { name: 'notFound' };
    }
  }
  return { name: 'notFound' };
}

export function articlePath(articleUid: string): string {
  return `/reader/articles/${encodeURIComponent(articleUid)}`;
}

export function articleOnlyPath(articleUid: string): string {
  return `${articlePath(articleUid)}?view=${ARTICLE_ONLY_VIEW}`;
}

export function ReaderLink({
  articleUid,
  children,
  ...rest
}: {
  articleUid: string;
  children: ReactNode;
} & Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href'>) {
  return (
    <Link
      to={articlePath(articleUid)}
      className="article-link"
      {...rest}
    >
      {children}
    </Link>
  );
}
