import { useCallback, useEffect, useState } from 'react';
import { isAbortError } from '../../api';
import { useApi } from '../../hooks/useApi';
import type { ArticleDetail } from '../../types';

export interface ArticleDetailResource {
  status: 'loading' | 'ready' | 'error';
  article: ArticleDetail | null;
  error: string | null;
}

const LOADING: ArticleDetailResource = { status: 'loading', article: null, error: null };

/** Fetches only the article. The full reader's canvas and grammar requests never run here. */
export function useArticleDetail(articleUid: string) {
  const api = useApi();
  const [resource, setResource] = useState<ArticleDetailResource>(LOADING);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    let active = true;
    setResource(LOADING);
    void api
      .get<ArticleDetail>(`/read/articles/${encodeURIComponent(articleUid)}`, {
        signal: controller.signal,
      })
      .then((article) => {
        if (active) setResource({ status: 'ready', article, error: null });
      })
      .catch((caught: unknown) => {
        if (!active || isAbortError(caught)) return;
        setResource({
          status: 'error',
          article: null,
          error:
            caught instanceof Error && caught.message
              ? caught.message
              : '无法加载文章，请稍后重试。',
        });
      });
    return () => {
      active = false;
      controller.abort();
    };
  }, [api, articleUid, attempt]);

  const retry = useCallback(() => setAttempt((value) => value + 1), []);
  return { ...resource, retry };
}
