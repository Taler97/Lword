import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, isAbortError } from '../api';
import { readGrammarText } from '../domain/anchor';
import type { NormalizedSelection } from '../domain/anchor';
import {
  normalizeGrammarLayer,
  validateGrammarTextLength,
} from '../domain/grammar';
import type {
  ArticleDetail,
  CanvasPayload,
  GrammarLayer,
} from '../types';
import { useApi } from './useApi';

const GRAMMAR_TIMEOUT_MS = 30_000;
const ARTICLE_PATH = '/read/articles';

export interface Resource<T> {
  status: 'loading' | 'ready' | 'error';
  data: T | null;
  error: string | null;
}

export type ParseStatus = 'idle' | 'parsing' | 'error';

export interface ParseState {
  status: ParseStatus;
  error: string | null;
  /** Last failed/last requested selection, used for the explicit retry. */
  target: NormalizedSelection | null;
}

function loading<T>(previous: Resource<T> | null = null): Resource<T> {
  return {
    status: 'loading',
    data: previous?.data ?? null,
    error: null,
  };
}

function failure<T>(error: unknown, fallback: string): Resource<T> {
  return {
    status: 'error',
    data: null,
    error: error instanceof Error && error.message ? error.message : fallback,
  };
}

function abortableMessage(error: unknown, fallback: string): string {
  return error instanceof Error && error.message ? error.message : fallback;
}

/**
 * Starts article, L1 canvas and L2 grammar GETs independently and in parallel.
 * A grammar failure only moves `grammar` to error; article and canvas remain
 * usable. Grammar parsing is explicit, single-flight, 30s-abortable, and never
 * touches canvas state or issues a canvas request.
 */
export function useReaderResources(articleUid: string) {
  const api = useApi();
  const base = `${ARTICLE_PATH}/${encodeURIComponent(articleUid)}`;

  const [article, setArticle] = useState<Resource<ArticleDetail>>({
    status: 'loading',
    data: null,
    error: null,
  });
  const [canvas, setCanvas] = useState<Resource<CanvasPayload>>({
    status: 'loading',
    data: null,
    error: null,
  });
  const [grammar, setGrammar] = useState<Resource<GrammarLayer>>({
    status: 'loading',
    data: null,
    error: null,
  });

  const articleAbort = useRef<AbortController | null>(null);
  const canvasAbort = useRef<AbortController | null>(null);
  const grammarAbort = useRef<AbortController | null>(null);
  const grammarRef = useRef(grammar);
  const articleRef = useRef(article);
  const parseAbort = useRef<AbortController | null>(null);
  const parseTimer = useRef<number | null>(null);
  const parsingRef = useRef(false);
  const deleteRef = useRef(false);

  useEffect(() => {
    grammarRef.current = grammar;
  }, [grammar]);
  useEffect(() => {
    articleRef.current = article;
  }, [article]);

  const loadArticle = useCallback(async () => {
    articleAbort.current?.abort();
    const controller = new AbortController();
    articleAbort.current = controller;
    setArticle((previous) => loading(previous));
    try {
      const data = await api.get<ArticleDetail>(base, { signal: controller.signal });
      if (!controller.signal.aborted) {
        setArticle({ status: 'ready', data, error: null });
      }
    } catch (error) {
      if (!controller.signal.aborted && !isAbortError(error)) {
        setArticle(failure(error, '无法加载文章，请稍后重试。'));
      }
    }
  }, [api, base]);

  const loadCanvas = useCallback(async () => {
    canvasAbort.current?.abort();
    const controller = new AbortController();
    canvasAbort.current = controller;
    setCanvas((previous) => loading(previous));
    try {
      const data = await api.get<CanvasPayload>(`${base}/canvas`, {
        signal: controller.signal,
      });
      if (!controller.signal.aborted) {
        setCanvas({ status: 'ready', data, error: null });
      }
    } catch (error) {
      if (!controller.signal.aborted && !isAbortError(error)) {
        setCanvas(failure(error, '无法加载用户标注，请稍后重试。'));
      }
    }
  }, [api, base]);

  const loadGrammar = useCallback(async () => {
    grammarAbort.current?.abort();
    const controller = new AbortController();
    grammarAbort.current = controller;
    setGrammar((previous) => loading(previous));
    try {
      const data = await api.get<GrammarLayer>(`${base}/grammar`, {
        signal: controller.signal,
      });
      if (!controller.signal.aborted) {
        setGrammar({ status: 'ready', data: normalizeGrammarLayer(data), error: null });
      }
    } catch (error) {
      if (!controller.signal.aborted && !isAbortError(error)) {
        setGrammar((previous) => ({
          status: 'error',
          // Keep an already-shown layer if a manual refresh fails.
          data: previous.data,
          error: abortableMessage(error, '无法加载 AI 语法标注，请稍后重试。'),
        }));
      }
    }
  }, [api, base]);

  useEffect(() => {
    void loadArticle();
    void loadCanvas();
    void loadGrammar();
    return () => {
      articleAbort.current?.abort();
      canvasAbort.current?.abort();
      grammarAbort.current?.abort();
      parseAbort.current?.abort();
      if (parseTimer.current !== null) window.clearTimeout(parseTimer.current);
      parseTimer.current = null;
      parseAbort.current = null;
      parsingRef.current = false;
    };
  }, [loadArticle, loadCanvas, loadGrammar]);

  const [parseState, setParseState] = useState<ParseState>({
    status: 'idle',
    error: null,
    target: null,
  });
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  const requestParse = useCallback(
    async (selection: NormalizedSelection) => {
      if (parsingRef.current) return;
      if (selection.kind !== 'sentence' && selection.kind !== 'paragraph') {
        setParseState({
          status: 'error',
          error:
            selection.kind === 'cross-paragraph'
              ? selection.message
              : '选区为空，请先选择一整句或一整段。',
          target: null,
        });
        return;
      }
      const articleData = articleRef.current.data;
      if (!articleData) {
        setParseState({
          status: 'error',
          error: '正文尚未加载，无法拆分。',
          target: selection,
        });
        return;
      }
      const rebuilt = readGrammarText(articleData.body, selection.anchor);
      if (!rebuilt || !(rebuilt.text.length > 0)) {
        setParseState({
          status: 'error',
          error: '选区已不在当前正文中，请重新选择一整句或一整段。',
          target: null,
        });
        return;
      }
      const lengthError = validateGrammarTextLength(rebuilt.text);
      if (lengthError) {
        setParseState({ status: 'error', error: lengthError, target: null });
        return;
      }

      const controller = new AbortController();
      parseAbort.current = controller;
      parsingRef.current = true;
      setParseState({ status: 'parsing', error: null, target: selection });
      let timedOut = false;
      parseTimer.current = window.setTimeout(() => {
        timedOut = true;
        controller.abort();
      }, GRAMMAR_TIMEOUT_MS);

      try {
        const layer = await api.post<GrammarLayer>(
          `${base}/grammar/parse`,
          { text: rebuilt.text, anchor: selection.anchor },
          { signal: controller.signal },
        );
        if (parseAbort.current !== controller) return;
        const normalized = normalizeGrammarLayer(layer);
        grammarRef.current = { status: 'ready', data: normalized, error: null };
        setGrammar({ status: 'ready', data: normalized, error: null });
        setParseState({ status: 'idle', error: null, target: null });
      } catch (error) {
        if (parseAbort.current !== controller) return;
        // Crucially, do not touch grammarRef/grammar here: old L2 survives.
        const message = timedOut
          ? '拆分超时（30 秒），旧标注已保留，可重试。'
          : error instanceof Error && error.message
            ? error.message
            : '拆分失败，旧标注已保留，请重试。';
        setParseState({ status: 'error', error: message, target: selection });
      } finally {
        if (parseAbort.current === controller) {
          parseAbort.current = null;
          parsingRef.current = false;
          if (parseTimer.current !== null) window.clearTimeout(parseTimer.current);
          parseTimer.current = null;
        }
      }
    },
    [api, base],
  );

  const retryParse = useCallback(async () => {
    if (parseState.status !== 'error' || !parseState.target) return;
    await requestParse(parseState.target);
  }, [parseState.status, parseState.target, requestParse]);

  const clearParseError = useCallback(() => {
    setParseState((previous) =>
      previous.status === 'error' ? { status: 'idle', error: null, target: null } : previous,
    );
  }, []);

  const deleteItem = useCallback(
    async (itemId: string): Promise<boolean> => {
      if (deleteRef.current) return false;
      deleteRef.current = true;
      setDeletingId(itemId);
      setDeleteError(null);
      try {
        const layer = await api.del<GrammarLayer>(
          `${base}/grammar/items/${encodeURIComponent(itemId)}`,
        );
        const normalized = normalizeGrammarLayer(layer);
        grammarRef.current = { status: 'ready', data: normalized, error: null };
        setGrammar({ status: 'ready', data: normalized, error: null });
        return true;
      } catch (error) {
        if (error instanceof ApiError && error.status === 401) return false;
        setDeleteError(
          error instanceof Error && error.message
            ? error.message
            : '清除 AI 标注失败，请重试。',
        );
        return false;
      } finally {
        deleteRef.current = false;
        setDeletingId(null);
      }
    },
    [api, base],
  );

  return {
    article,
    canvas,
    grammar,
    retryArticle: loadArticle,
    retryCanvas: loadCanvas,
    retryGrammar: loadGrammar,
    parseState,
    requestParse,
    retryParse,
    clearParseError,
    deletingId,
    deleteError,
    clearDeleteError: () => setDeleteError(null),
    deleteItem,
  };
}
