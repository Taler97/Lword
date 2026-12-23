import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import type { RefObject } from 'react';
import { ApiError, isAbortError } from '../../api';
import { useApi } from '../../hooks/useApi';
import type { Article, ArticleBody, SentenceToken } from '../../types';
import type { LookupMatched, LookupResult, LookupTarget, NotebookAddResult, NotebookPage } from '../../domain/wordLookup';
import {
  formTypeLabel,
  formTypeLabelsForWord,
  isWordInNotebookPage,
  lookupForm,
  lookupTarget,
  tokenAtOffset,
  tokenEndingAtOffset,
} from '../../domain/wordLookup';

const LONG_PRESS_MS = 520;
const MOVE_TOLERANCE_PX = 8;
const CLICK_GUARD_MS = 700;
const LOOKUP_HIGHLIGHT = 'retain-lookup';
const LOOKUP_UNAVAILABLE = '查词暂时不可用，稍后再试';
const NOTEBOOK_PAGE_SIZE = 100;
const MIN_POPOVER_ROOM = 72;
const POPOVER_GAP = 12;
const POPOVER_SIDE_MARGIN = 12;
const ARROW_INSET = 22;

type Membership = 'idle' | 'checking' | 'member' | 'not-member' | 'unknown' | 'saving';

interface LookupDisplay {
  requestId: number;
  target: LookupTarget;
  anchorRectIndex: number;
  result: LookupResult | null;
  membership: Membership;
  addError: string | null;
}

interface PressState {
  pointerId: number;
  pointerType: string;
  x: number;
  y: number;
  target: LookupTarget;
  anchorRectIndex: number;
  timer: number | null;
  longPressed: boolean;
  openerFocus: HTMLElement | null;
}

interface PointHit {
  target: LookupTarget;
  anchorRectIndex: number;
}

function rangeForTarget(root: HTMLElement, target: LookupTarget): Range | null {
  const host = root.querySelector<HTMLElement>(
    `[data-para="${target.paragraphIndex}"] [data-sentence="${target.sentenceIndex}"] [data-l0-body]`,
  );
  const node = host?.firstChild;
  if (!node || node.nodeType !== Node.TEXT_NODE) return null;
  const text = node.nodeValue ?? '';
  if (target.start < 0 || target.end > text.length || target.end <= target.start) return null;
  const range = document.createRange();
  range.setStart(node, target.start);
  range.setEnd(node, target.end);
  return range;
}

function usableRects(range: Range): DOMRect[] {
  const rects = Array.from(range.getClientRects()).filter((rect) => rect.width > 0 && rect.height > 0);
  if (rects.length > 0) return rects;
  const bounding = range.getBoundingClientRect();
  return bounding.width > 0 && bounding.height > 0 ? [bounding] : [];
}

function pointInRect(x: number, y: number, rect: { left: number; right: number; top: number; bottom: number }): boolean {
  return x >= rect.left && x < rect.right && y >= rect.top && y < rect.bottom;
}

function nearestRectIndex(rects: DOMRect[], x: number, y: number): number {
  if (rects.length === 0) return 0;
  let best = 0;
  let bestDistance = Number.POSITIVE_INFINITY;
  for (let index = 0; index < rects.length; index += 1) {
    const rect = rects[index];
    if (pointInRect(x, y, rect)) return index;
    const dx = x < rect.left ? rect.left - x : x >= rect.right ? x - rect.right : 0;
    const dy = y < rect.top ? rect.top - y : y >= rect.bottom ? y - rect.bottom : 0;
    const distance = dx * dx + dy * dy;
    if (distance < bestDistance) {
      bestDistance = distance;
      best = index;
    }
  }
  return best;
}

function caretAtPoint(x: number, y: number): { node: Node; offset: number } | null {
  const caretDocument = document as Document & {
    caretRangeFromPoint?: (clientX: number, clientY: number) => Range | null;
    caretPositionFromPoint?: (clientX: number, clientY: number) => { offsetNode: Node; offset: number } | null;
  };
  if (typeof caretDocument.caretRangeFromPoint === 'function') {
    const range = caretDocument.caretRangeFromPoint(x, y);
    if (range) return { node: range.startContainer, offset: range.startOffset };
  }
  if (typeof caretDocument.caretPositionFromPoint === 'function') {
    const position = caretDocument.caretPositionFromPoint(x, y);
    if (position) return { node: position.offsetNode, offset: position.offset };
  }
  return null;
}

function sentenceHostForNode(node: Node, root: HTMLElement): HTMLElement | null {
  let element: Element | null = node.nodeType === Node.ELEMENT_NODE ? (node as Element) : node.parentElement;
  if (!element) return null;
  const host = element.closest<HTMLElement>('[data-l0-body]');
  return host && root.contains(host) ? host : null;
}

function sentenceCoordinates(host: HTMLElement, root: HTMLElement): { paragraphIndex: number; sentenceIndex: number } | null {
  const sentenceElement = host.closest<HTMLElement>('[data-sentence]');
  const paragraphElement = host.closest<HTMLElement>('[data-para]');
  if (!sentenceElement || !paragraphElement || !root.contains(sentenceElement)) return null;
  const paragraphIndex = Number(paragraphElement.dataset.para);
  const sentenceIndex = Number(sentenceElement.dataset.sentence);
  if (!Number.isInteger(paragraphIndex) || !Number.isInteger(sentenceIndex)) return null;
  return { paragraphIndex, sentenceIndex };
}

function tokenTargetForSentence(host: HTMLElement, body: ArticleBody, coordinates: { paragraphIndex: number; sentenceIndex: number }, token: Pick<SentenceToken, 'text' | 'start' | 'end'>): LookupTarget | null {
  const sentence = body.paragraphs[coordinates.paragraphIndex]?.sentences[coordinates.sentenceIndex];
  if (!sentence || host.textContent !== sentence.text) return null;
  return lookupTarget(coordinates.paragraphIndex, coordinates.sentenceIndex, token);
}

function findLookupAtPoint(root: HTMLElement, body: ArticleBody, x: number, y: number): PointHit | null {
  const caret = caretAtPoint(x, y);
  if (caret) {
    const host = sentenceHostForNode(caret.node, root);
    if (host) {
      const coordinates = sentenceCoordinates(host, root);
      const sentence = coordinates
        ? body.paragraphs[coordinates.paragraphIndex]?.sentences[coordinates.sentenceIndex]
        : undefined;
      const tokens = sentence?.tokens ?? [];
      const offset = Math.max(0, Math.min(caret.offset, host.textContent?.length ?? 0));
      const token = tokenAtOffset(tokens, offset) ?? tokenEndingAtOffset(tokens, offset);
      if (token && coordinates) {
        const target = tokenTargetForSentence(host, body, coordinates, token);
        if (target) {
          const range = rangeForTarget(root, target);
          const rects = range ? usableRects(range) : [];
          if (rects.length === 0 || rects.some((rect) => pointInRect(x, y, rect))) {
            return { target, anchorRectIndex: rects.length === 0 ? 0 : nearestRectIndex(rects, x, y) };
          }
        }
      }
    }
  }

  // Glyph geometry is a fallback for engines whose caret API does not report
  // the grabbed character or resolves the right half of the last glyph to end.
  for (let paragraphIndex = 0; paragraphIndex < body.paragraphs.length; paragraphIndex += 1) {
    const sentenceList = body.paragraphs[paragraphIndex].sentences;
    for (let sentenceIndex = 0; sentenceIndex < sentenceList.length; sentenceIndex += 1) {
      const tokens = sentenceList[sentenceIndex].tokens ?? [];
      for (const token of tokens) {
        const target = lookupTarget(paragraphIndex, sentenceIndex, token);
        if (!target) continue;
        const range = rangeForTarget(root, target);
        if (!range) continue;
        const rects = usableRects(range);
        const index = rects.findIndex((rect) => pointInRect(x, y, rect));
        if (index >= 0) return { target, anchorRectIndex: index };
      }
    }
  }
  return null;
}

function installLookupHighlight(range: Range) {
  if (typeof CSS === 'undefined' || !CSS.highlights || typeof Highlight === 'undefined') return;
  CSS.highlights.delete(LOOKUP_HIGHLIGHT);
  CSS.highlights.set(LOOKUP_HIGHLIGHT, new Highlight(range));
}

function clearLookupHighlight() {
  if (typeof CSS !== 'undefined' && CSS.highlights) CSS.highlights.delete(LOOKUP_HIGHLIGHT);
}

interface WordLookupProps {
  article: Article;
  rootRef: RefObject<HTMLDivElement | null>;
  onClearSelection: () => void;
}

export function WordLookup({ article, rootRef, onClearSelection }: WordLookupProps) {
  const api = useApi();
  const titleId = useId();
  const [lookup, setLookupState] = useState<LookupDisplay | null>(null);
  const lookupRef = useRef<LookupDisplay | null>(null);
  const [toast, setToast] = useState<{ id: number; message: string } | null>(null);
  const toastIdRef = useRef(0);
  const requestSeqRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);
  const returnFocusRef = useRef<HTMLElement | null>(null);
  const popoverRef = useRef<HTMLDivElement>(null);
  const focusedRequestRef = useRef<number | null>(null);
  const pressRef = useRef<PressState | null>(null);
  const clickGuardUntilRef = useRef(0);
  const positionFrameRef = useRef<number | null>(null);
  const lastResolutionRef = useRef<string | null>(null);
  const mountedRef = useRef(true);

  const setLookup = useCallback((next: LookupDisplay | null) => {
    lookupRef.current = next;
    setLookupState(next);
  }, []);

  const showToast = useCallback((message: string) => {
    toastIdRef.current += 1;
    setToast({ id: toastIdRef.current, message });
  }, []);

  useEffect(() => {
    if (!toast) return;
    const currentId = toast.id;
    const timer = window.setTimeout(() => {
      setToast((current) => (current?.id === currentId ? null : current));
    }, 3600);
    return () => window.clearTimeout(timer);
  }, [toast]);

  const cancelPendingPress = useCallback(() => {
    const pending = pressRef.current;
    if (pending?.timer != null) window.clearTimeout(pending.timer);
    pressRef.current = null;
  }, []);

  const closeLookup = useCallback((restoreFocus = true) => {
    requestSeqRef.current += 1;
    abortRef.current?.abort();
    abortRef.current = null;
    cancelPendingPress();
    clearLookupHighlight();
    const previous = returnFocusRef.current;
    returnFocusRef.current = null;
    lastResolutionRef.current = null;
    lookupRef.current = null;
    setLookupState(null);
    if (restoreFocus && previous && previous.isConnected) previous.focus({ preventScroll: true });
  }, [cancelPendingPress]);

  const updateLookupFor = useCallback((requestId: number, update: (current: LookupDisplay) => LookupDisplay) => {
    const current = lookupRef.current;
    if (!current || current.requestId !== requestId) return false;
    const next = update(current);
    lookupRef.current = next;
    setLookupState(next);
    return true;
  }, []);

  const checkNotebookMembership = useCallback(async (requestId: number, wordId: string, signal: AbortSignal) => {
    try {
      let pageNumber = 1;
      for (let attempts = 0; attempts < 500; attempts += 1) {
        if (signal.aborted || requestSeqRef.current !== requestId) return;
        const page = await api.get<NotebookPage>(
          `/srs/notebook?page=${pageNumber}&page_size=${NOTEBOOK_PAGE_SIZE}`,
          { signal },
        );
        if (signal.aborted || requestSeqRef.current !== requestId) return;
        if (isWordInNotebookPage(page, wordId)) {
          updateLookupFor(requestId, (current) => ({ ...current, membership: 'member' }));
          return;
        }
        const total = Number.isFinite(page.total) ? page.total : 0;
        if (page.items.length === 0 || pageNumber * page.page_size >= total) break;
        pageNumber += 1;
      }
      if (signal.aborted || requestSeqRef.current !== requestId) return;
      updateLookupFor(requestId, (current) => ({ ...current, membership: 'not-member' }));
    } catch (error) {
      if (signal.aborted || requestSeqRef.current !== requestId || isAbortError(error)) return;
      if (error instanceof ApiError && error.status === 401) return;
      updateLookupFor(requestId, (current) => ({ ...current, membership: 'unknown' }));
    }
  }, [api, updateLookupFor]);

  const openLookup = useCallback((hit: PointHit, openerFocus: HTMLElement | null) => {
    const root = rootRef.current;
    if (!root) return;
    const form = lookupForm(hit.target.text);
    if (!form) return;
    const anchorRange = rangeForTarget(root, hit.target);
    if (!anchorRange) return;
    const hadActiveLookup = lookupRef.current !== null;
    if (!hadActiveLookup) {
      returnFocusRef.current = openerFocus && openerFocus !== document.body ? openerFocus : null;
    }
    abortRef.current?.abort();
    requestSeqRef.current += 1;
    const requestId = requestSeqRef.current;
    const controller = new AbortController();
    abortRef.current = controller;
    clickGuardUntilRef.current = performance.now() + CLICK_GUARD_MS;
    lastResolutionRef.current = null;
    onClearSelection();
    installLookupHighlight(anchorRange);
    const next: LookupDisplay = {
      requestId,
      target: hit.target,
      anchorRectIndex: hit.anchorRectIndex,
      result: null,
      membership: 'idle',
      addError: null,
    };
    setLookup(next);

    void (async () => {
      try {
        const result = await api.post<LookupResult>(
          `/read/articles/${encodeURIComponent(article.article_uid)}/lookup`,
          { form },
          { signal: controller.signal },
        );
        if (controller.signal.aborted || requestSeqRef.current !== requestId) return;
        const found = result.found && result.word !== null;
        const current = lookupRef.current;
        if (!current || current.requestId !== requestId) return;
        const updated: LookupDisplay = {
          ...current,
          result,
          membership: found ? 'checking' : 'idle',
          addError: null,
        };
        lookupRef.current = updated;
        setLookupState(updated);
        if (found && result.word) {
          void checkNotebookMembership(requestId, result.word.word_id, controller.signal);
        }
      } catch (error) {
        if (isAbortError(error) || requestSeqRef.current !== requestId) return;
        if (error instanceof ApiError && error.status === 401) {
          closeLookup(true);
          return;
        }
        closeLookup(true);
        showToast(LOOKUP_UNAVAILABLE);
      }
    })();
  }, [api, article.article_uid, checkNotebookMembership, closeLookup, onClearSelection, rootRef, setLookup, showToast]);

  const addToNotebook = useCallback(async () => {
    const current = lookupRef.current;
    const word = current?.result?.found ? current.result.word : null;
    if (!current || !word) return;
    if (current.membership === 'member' || current.membership === 'saving' || current.membership === 'checking') return;
    const requestId = current.requestId;
    const previousMembership: Membership = current.membership === 'unknown' ? 'unknown' : 'not-member';
    updateLookupFor(requestId, (value) => ({ ...value, membership: 'saving', addError: null }));
    try {
      const result = await api.post<NotebookAddResult>(
        `/read/articles/${encodeURIComponent(article.article_uid)}/notebook`,
        { word_ids: [word.word_id] },
      );
      const succeeded = result.succeeded > 0 && result.added.includes(word.word_id);
      if (succeeded) {
        updateLookupFor(requestId, (value) => ({ ...value, membership: 'member', addError: null }));
        showToast('已加入生词本');
        return;
      }
      updateLookupFor(requestId, (value) => ({ ...value, membership: previousMembership, addError: '加入生词本失败，请稍后再试' }));
    } catch (error) {
      if (isAbortError(error)) return;
      if (error instanceof ApiError && error.status === 401) return;
      updateLookupFor(requestId, (value) => ({ ...value, membership: previousMembership, addError: '加入生词本失败，请稍后再试' }));
      if (requestSeqRef.current === requestId && mountedRef.current) showToast('加入生词本失败，请稍后再试');
    }
  }, [api, article.article_uid, showToast, updateLookupFor]);

  const positionLookup = useCallback(() => {
    const current = lookupRef.current;
    const popover = popoverRef.current;
    const root = rootRef.current;
    if (!current || !popover || !root) return;
    const range = rangeForTarget(root, current.target);
    if (!range) {
      closeLookup(false);
      return;
    }
    const rects = usableRects(range);
    if (rects.length === 0) {
      closeLookup(false);
      return;
    }
    const rect = rects[Math.min(current.anchorRectIndex, rects.length - 1)];
    const viewportWidth = document.documentElement.clientWidth || window.innerWidth;
    const viewportHeight = window.innerHeight || document.documentElement.clientHeight;
    const header = document.querySelector<HTMLElement>('.app-header');
    const topLimit = (header ? header.getBoundingClientRect().bottom : 0) + 6;
    const compact = window.matchMedia('(max-width: 1040px)').matches;
    const bottomLimit = viewportHeight - (compact ? 78 : 16);
    const anchorVisible =
      rect.width > 0 &&
      rect.height > 0 &&
      rect.bottom > topLimit &&
      rect.top < bottomLimit &&
      rect.right > 0 &&
      rect.left < viewportWidth;
    if (!anchorVisible) {
      closeLookup(false);
      return;
    }
    const roomAbove = rect.top - topLimit - POPOVER_GAP;
    const roomBelow = bottomLimit - rect.bottom - POPOVER_GAP;
    if (Math.max(roomAbove, roomBelow) < MIN_POPOVER_ROOM) {
      closeLookup(false);
      return;
    }
    const placement = roomAbove >= roomBelow ? 'above' : 'below';
    const available = Math.floor(Math.max(0, placement === 'above' ? roomAbove : roomBelow));
    popover.style.maxHeight = '';
    popover.dataset.placement = placement;
    const measured = popover.getBoundingClientRect();
    const width = measured.width || popover.offsetWidth || Math.min(352, viewportWidth - 24);
    const height = Math.min(measured.height || popover.offsetHeight || 0, available);
    popover.style.maxHeight = `${available}px`;
    const proposedTop = placement === 'above' ? rect.top - POPOVER_GAP - height : rect.bottom + POPOVER_GAP;
    const top = Math.min(Math.max(proposedTop, topLimit), Math.max(topLimit, bottomLimit - height));
    const centeredLeft = rect.left + rect.width / 2 - width / 2;
    const maxLeft = Math.max(POPOVER_SIDE_MARGIN, viewportWidth - width - POPOVER_SIDE_MARGIN);
    const left = Math.min(Math.max(centeredLeft, POPOVER_SIDE_MARGIN), maxLeft);
    const arrowMin = Math.min(ARROW_INSET, width / 2);
    const arrowMax = Math.max(arrowMin, width - ARROW_INSET);
    const arrowX = Math.min(Math.max(rect.left + rect.width / 2 - left, arrowMin), arrowMax);
    popover.style.top = `${Math.round(top)}px`;
    popover.style.left = `${Math.round(left)}px`;
    popover.style.setProperty('--lookup-arrow-x', `${Math.round(arrowX)}px`);
  }, [closeLookup, rootRef]);

  const schedulePosition = useCallback(() => {
    if (positionFrameRef.current !== null) return;
    positionFrameRef.current = window.requestAnimationFrame(() => {
      positionFrameRef.current = null;
      if (mountedRef.current) positionLookup();
    });
  }, [positionLookup]);

  useLayoutEffect(() => {
    if (!lookup) return;
    const popover = popoverRef.current;
    if (popover && focusedRequestRef.current !== lookup.requestId) {
      focusedRequestRef.current = lookup.requestId;
      popover.focus({ preventScroll: true });
    }
    positionLookup();
  });

  useEffect(() => {
    mountedRef.current = true;
    const root = rootRef.current;
    if (!root) return;

    const onPointerDown = (event: PointerEvent) => {
      if (event.isPrimary === false) return;
      if (event.button !== 0) return;
      const rootElement = rootRef.current;
      if (!rootElement) return;
      const hit = findLookupAtPoint(rootElement, article.body, event.clientX, event.clientY);
      if (!hit) return;
      cancelPendingPress();
      const active = document.activeElement;
      const openerFocus = active instanceof HTMLElement && active !== document.body ? active : null;
      const pending: PressState = {
        pointerId: event.pointerId,
        pointerType: event.pointerType || 'mouse',
        x: event.clientX,
        y: event.clientY,
        target: hit.target,
        anchorRectIndex: hit.anchorRectIndex,
        timer: null,
        longPressed: false,
        openerFocus,
      };
      pending.timer = window.setTimeout(() => {
        const current = pressRef.current;
        if (!current || current.timer !== pending.timer) return;
        current.timer = null;
        current.longPressed = true;
        clickGuardUntilRef.current = performance.now() + CLICK_GUARD_MS;
        onClearSelection();
        openLookup({ target: current.target, anchorRectIndex: current.anchorRectIndex }, current.openerFocus);
      }, LONG_PRESS_MS);
      pressRef.current = pending;
    };

    const onPointerMove = (event: PointerEvent) => {
      const pending = pressRef.current;
      if (!pending || pending.longPressed || event.pointerId !== pending.pointerId) return;
      if (Math.hypot(event.clientX - pending.x, event.clientY - pending.y) > MOVE_TOLERANCE_PX) cancelPendingPress();
    };

    const onPointerUp = (event: PointerEvent) => {
      const pending = pressRef.current;
      if (!pending || event.pointerId !== pending.pointerId) return;
      if (pending.timer != null) window.clearTimeout(pending.timer);
      pressRef.current = null;
      if (pending.longPressed) {
        // Touch long-press may also start a native word selection. The lookup
        // window must own that gesture, not turn it into a sentence selection.
        onClearSelection();
        return;
      }
      if (Math.hypot(event.clientX - pending.x, event.clientY - pending.y) > MOVE_TOLERANCE_PX) return;
      const targetNode = event.target instanceof Node ? event.target : null;
      if (!targetNode || !root.contains(targetNode)) return;
      const nativeSelection = window.getSelection();
      if (nativeSelection && nativeSelection.rangeCount > 0 && !nativeSelection.isCollapsed) return;
      openLookup({ target: pending.target, anchorRectIndex: pending.anchorRectIndex }, pending.openerFocus);
    };

    const onPointerCancel = (event: PointerEvent) => {
      const pending = pressRef.current;
      if (!pending || event.pointerId !== pending.pointerId) return;
      if (!pending.longPressed) cancelPendingPress();
    };

    const onScroll = () => {
      cancelPendingPress();
      if (lookupRef.current) schedulePosition();
    };

    const onResize = () => {
      if (lookupRef.current) schedulePosition();
    };

    const onContextMenu = (event: MouseEvent) => {
      const pending = pressRef.current;
      if (pending?.target && pending.pointerType !== 'mouse') {
        event.preventDefault();
        return;
      }
      if (performance.now() < clickGuardUntilRef.current) event.preventDefault();
    };

    const onSelectStart = (event: Event) => {
      const pending = pressRef.current;
      if (pending?.target && pending.pointerType !== 'mouse') event.preventDefault();
    };

    const onDocumentPointerDown = (event: PointerEvent) => {
      if (!lookupRef.current) return;
      const popover = popoverRef.current;
      if (popover && event.target instanceof Node && popover.contains(event.target)) return;
      closeLookup(true);
    };

    const onDocumentClick = (event: MouseEvent) => {
      if (!lookupRef.current) return;
      if (performance.now() < clickGuardUntilRef.current) return;
      const popover = popoverRef.current;
      if (popover && event.target instanceof Node && popover.contains(event.target)) return;
      closeLookup(true);
    };

    const onDocumentKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || !lookupRef.current) return;
      event.preventDefault();
      event.stopPropagation();
      closeLookup(true);
    };

    addEventListener('pointermove', onPointerMove, { passive: true });
    addEventListener('pointerup', onPointerUp, { passive: true });
    addEventListener('pointercancel', onPointerCancel, { passive: true });
    addEventListener('resize', onResize, { passive: true });
    addEventListener('blur', cancelPendingPress);
    document.addEventListener('pointerdown', onDocumentPointerDown, true);
    document.addEventListener('click', onDocumentClick);
    document.addEventListener('keydown', onDocumentKeyDown);
    document.addEventListener('scroll', onScroll, { capture: true, passive: true });
    window.visualViewport?.addEventListener('resize', onResize);
    window.visualViewport?.addEventListener('scroll', onScroll);
    root.addEventListener('pointerdown', onPointerDown);
    root.addEventListener('contextmenu', onContextMenu);
    root.addEventListener('selectstart', onSelectStart);

    return () => {
      mountedRef.current = false;
      cancelPendingPress();
      removeEventListener('pointermove', onPointerMove);
      removeEventListener('pointerup', onPointerUp);
      removeEventListener('pointercancel', onPointerCancel);
      removeEventListener('resize', onResize);
      removeEventListener('blur', cancelPendingPress);
      document.removeEventListener('pointerdown', onDocumentPointerDown, true);
      document.removeEventListener('click', onDocumentClick);
      document.removeEventListener('keydown', onDocumentKeyDown);
      document.removeEventListener('scroll', onScroll, true);
      window.visualViewport?.removeEventListener('resize', onResize);
      window.visualViewport?.removeEventListener('scroll', onScroll);
      root.removeEventListener('pointerdown', onPointerDown);
      root.removeEventListener('contextmenu', onContextMenu);
      root.removeEventListener('selectstart', onSelectStart);
      if (positionFrameRef.current !== null) {
        window.cancelAnimationFrame(positionFrameRef.current);
        positionFrameRef.current = null;
      }
      abortRef.current?.abort();
      clearLookupHighlight();
    };
  }, [article.body, cancelPendingPress, closeLookup, onClearSelection, openLookup, rootRef, schedulePosition]);

  const word = lookup?.result?.found ? lookup.result.word : null;
  const matched: LookupMatched[] = lookup?.result?.matched ?? [];
  const formLabels = word ? formTypeLabelsForWord(matched, word.word_id) : [];
  const showCandidates = Boolean(word && (lookup?.result?.ambiguous || matched.length > 1));
  const hasPhonetics = Boolean(word && (word.phonetic_uk || word.phonetic_us));
  const addButtonDisabled =
    lookup?.membership === 'member' ||
    lookup?.membership === 'saving' ||
    lookup?.membership === 'checking';
  const addButtonLabel = !lookup || lookup.membership === 'idle'
    ? '加入生词本'
    : lookup.membership === 'checking'
      ? '正在检查生词本…'
      : lookup.membership === 'saving'
        ? '正在加入…'
        : lookup.membership === 'member'
          ? '已加入生词本'
          : '加入生词本';

  if (!lookup) {
    return toast ? (
      <div className="word-lookup-toast" role="status" aria-live="polite">{toast.message}</div>
    ) : null;
  }

  return (
    <>
      <div
        ref={popoverRef}
        className="word-pop"
        role="dialog"
        aria-modal="false"
        aria-labelledby={titleId}
        tabIndex={-1}
        data-placement="below"
      >
        <div className="word-pop__arrow" aria-hidden="true" />
        <div className="word-pop__scroll">
          <div className="word-pop__head">
            <div>
              <p className="word-pop__kicker">点词查词</p>
              <h2 className="word-pop__title" id={titleId}>{lookup.target.text}</h2>
            </div>
            <button
              type="button"
              className="word-pop__close"
              aria-label="关闭查词窗"
              onClick={() => closeLookup(true)}
            >
              ×
            </button>
          </div>

          {!lookup.result ? (
            <p className="word-pop__loading" role="status">正在查词…</p>
          ) : word ? (
            <>
              <p className="word-pop__origin">
                <span>原文 {lookup.target.text}</span>
                <span aria-hidden="true"> → </span>
                <span>{word.lemma}</span>
                {formLabels.length > 0 ? (
                  <span className="word-pop__form-note"> · {formLabels.join(' / ')}</span>
                ) : null}
              </p>
              {hasPhonetics ? (
                <dl className="word-pop__phonetics">
                  {word.phonetic_uk ? (
                    <div><dt>UK</dt><dd>{word.phonetic_uk}</dd></div>
                  ) : null}
                  {word.phonetic_us ? (
                    <div><dt>US</dt><dd>{word.phonetic_us}</dd></div>
                  ) : null}
                </dl>
              ) : null}
              {(word.pos || word.gloss_zh) ? (
                <div className="word-pop__meaning">
                  {word.pos ? <span className="word-pop__pos">{word.pos}</span> : null}
                  {word.gloss_zh ? <p className="word-pop__gloss">{word.gloss_zh}</p> : null}
                </div>
              ) : null}
              {showCandidates ? (
                <section className="word-pop__candidates" aria-label="全部匹配候选">
                  <h3>这个词有 {matched.length} 个匹配</h3>
                  <ul>
                    {matched.map((candidate, index) => {
                      const label = formTypeLabel(candidate.form_type);
                      const isCurrent = candidate.word_id === word.word_id;
                      return (
                        <li key={`${candidate.word_id}-${candidate.hit}-${candidate.form_type ?? 'none'}-${index}`}>
                          <span className="word-pop__candidate-lemma">{candidate.lemma}</span>
                          {label ? <span className="word-pop__candidate-form">{label}</span> : null}
                          {isCurrent ? <span className="word-pop__candidate-current">当前词条</span> : null}
                        </li>
                      );
                    })}
                  </ul>
                  <p className="word-pop__hint">可结合原文判断具体词义。</p>
                </section>
              ) : null}
              <p className="word-pop__source">释义来源：词典返回</p>
              <div className="word-pop__actions">
                {lookup.addError ? (
                  <p className="word-pop__error" role="alert">{lookup.addError}</p>
                ) : null}
                <button
                  type="button"
                  className="button button--primary word-pop__add"
                  disabled={addButtonDisabled}
                  onClick={() => void addToNotebook()}
                >
                  {addButtonLabel}
                </button>
              </div>
            </>
          ) : (
            <div className="word-pop__empty">
              <p className="word-pop__empty-title">未收录</p>
              <p className="word-pop__hint">词典中暂时没有这个词条。</p>
            </div>
          )}
        </div>
      </div>
      {toast ? (
        <div className="word-lookup-toast" role="status" aria-live="polite">{toast.message}</div>
      ) : null}
    </>
  );
}
