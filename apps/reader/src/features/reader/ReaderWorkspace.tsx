import { useCallback, useEffect, useRef, useState } from 'react';
import type { NormalizedSelection } from '../../domain/anchor';
import { labelRangeKey } from '../../domain/anchor';
import { highlightAnnotationsForSelection } from '../../domain/canvasModel';
import { selectionFromDom } from '../../domain/domSelection';
import { readOffset, readScale } from '../../domain/viewState';
import { useCanvasEditor } from '../../hooks/useCanvasEditor';
import { useOverlayGeometry } from '../../hooks/useOverlayGeometry';
import type { ParseState, Resource } from '../../hooks/useReaderResources';
import type {
  Article,
  CanvasAnnotation,
  CanvasColor,
  CanvasPayload,
  GrammarItem,
  GrammarLayer,
} from '../../types';
import { ArticleBodyView } from './ArticleBodyView';
import { CanvasPanel } from './CanvasPanel';
import { GrammarPanel } from './GrammarPanel';
import { OverlayLayer } from './OverlayLayer';
import type { GrammarHighlight } from './OverlayLayer';
import { SelectionPanel } from './SelectionPanel';

const EMPTY_ANNOTATIONS: CanvasAnnotation[] = [];
const EMPTY_GRAMMAR_ITEMS: GrammarItem[] = [];

interface ReaderWorkspaceProps {
  article: Article;
  initialCanvas: CanvasPayload;
  grammar: Resource<GrammarLayer>;
  parseState: ParseState;
  deletingId: string | null;
  deleteError: string | null;
  retryGrammar: () => Promise<void>;
  requestParse: (selection: NormalizedSelection) => Promise<void>;
  retryParse: () => Promise<void>;
  clearParseError: () => void;
  clearDeleteError: () => void;
  deleteItem: (itemId: string) => Promise<boolean>;
}

export function ReaderWorkspace({
  article,
  initialCanvas,
  grammar,
  parseState,
  deletingId,
  deleteError,
  retryGrammar,
  requestParse,
  retryParse,
  clearParseError,
  clearDeleteError,
  deleteItem,
}: ReaderWorkspaceProps) {
  const rootRef = useRef<HTMLDivElement>(null);
  const stageRef = useRef<HTMLDivElement>(null);
  const editor = useCanvasEditor(article.article_uid, initialCanvas);
  const { state } = editor;
  const annotations = state.draft.annotations.items;
  const view = state.draft.view_state;
  const scale = readScale(view);
  const offset = readOffset(view);

  const items = grammar.data?.items ?? EMPTY_GRAMMAR_ITEMS;
  const grammarLoading = grammar.status === 'loading';
  const [selection, setSelection] = useState<NormalizedSelection | null>(null);
  const [showL1, setShowL1] = useState(true);
  const [showL2, setShowL2] = useState(true);
  const [selectedAnnotationId, setSelectedAnnotationId] = useState<string | null>(null);
  const [activeColor, setActiveColor] = useState<CanvasColor>('yellow');
  const [selectedItemId, setSelectedItemId] = useState<string | null>(null);
  const [highlightedLabel, setHighlightedLabel] = useState<GrammarHighlight | null>(null);

  const geometry = useOverlayGeometry({
    rootRef,
    stageRef,
    scale,
    body: article.body,
    annotations: showL1 ? annotations : EMPTY_ANNOTATIONS,
    grammarItems: showL2 ? items : EMPTY_GRAMMAR_ITEMS,
  });

  const captureSelection = useCallback(
    (clearWhenEmpty: boolean) => {
      const root = rootRef.current;
      if (!root) return;
      const native = window.getSelection();
      if (!native || native.rangeCount === 0 || native.isCollapsed) {
        if (clearWhenEmpty) setSelection(null);
        return;
      }
      const range = native.getRangeAt(0);
      if (!root.contains(range.commonAncestorContainer)) {
        if (clearWhenEmpty) setSelection(null);
        return;
      }
      const next = selectionFromDom(root, article.body, range);
      if (next) {
        setSelection(next);
      } else if (clearWhenEmpty) {
        setSelection(null);
      }
    },
    [article.body],
  );

  // selectionchange keeps dragging keyboard-selection responsive. A collapsed
  // native range after clicking a button must not erase the stored logical
  // selection, otherwise the primary "拆分语法" button would lose its target.
  useEffect(() => {
    const onSelectionChange = () => captureSelection(false);
    document.addEventListener('selectionchange', onSelectionChange);
    return () => document.removeEventListener('selectionchange', onSelectionChange);
  }, [captureSelection]);

  // A replacement layer or DELETE response can remove the selected item.
  useEffect(() => {
    if (selectedItemId && !items.some((item) => item.item_id === selectedItemId)) {
      setSelectedItemId(null);
    }
    if (highlightedLabel) {
      const item = items.find((candidate) => candidate.item_id === highlightedLabel.itemId);
      if (!item || highlightedLabel.labelIndex >= item.labels.length) {
        setHighlightedLabel(null);
      }
    }
  }, [items, selectedItemId, highlightedLabel]);

  useEffect(() => {
    if (
      selectedAnnotationId &&
      !annotations.some((annotation) => annotation.id === selectedAnnotationId)
    ) {
      setSelectedAnnotationId(null);
    }
  }, [annotations, selectedAnnotationId]);

  const clearSelection = () => {
    window.getSelection()?.removeAllRanges();
    setSelection(null);
  };

  const handleParse = () => {
    if (!selection || (selection.kind !== 'sentence' && selection.kind !== 'paragraph')) return;
    if (parseState.status === 'parsing' || grammarLoading) return;
    void requestParse(selection);
  };

  const handleRetryParse = () => {
    if (parseState.status === 'error' && parseState.target) void retryParse();
  };

  const handleCreateHighlight = () => {
    if (!selection || (selection.kind !== 'sentence' && selection.kind !== 'paragraph')) return;
    const candidates = highlightAnnotationsForSelection(article.body, selection, activeColor);
    const existingByRange = new Map<string, string>();
    for (const annotation of annotations) {
      if (annotation.type === 'highlight' && annotation.range) {
        existingByRange.set(labelRangeKey(annotation.range), annotation.id);
      }
    }
    const additions: CanvasAnnotation[] = [];
    let firstId: string | null = null;
    for (const candidate of candidates) {
      if (!candidate.range) continue;
      const key = labelRangeKey(candidate.range);
      const existingId = existingByRange.get(key);
      if (existingId) {
        if (firstId === null) firstId = existingId;
        continue;
      }
      existingByRange.set(key, candidate.id);
      additions.push(candidate);
      if (firstId === null) firstId = candidate.id;
    }
    if (additions.length > 0) editor.addAnnotations(additions);
    if (firstId !== null) {
      setSelectedAnnotationId(firstId);
      setShowL1(true);
    }
  };

  const handleDeleteAnnotation = (id: string) => {
    editor.removeAnnotations([id]);
    setSelectedAnnotationId((previous) => (previous === id ? null : previous));
  };

  const handleSelectAnnotation = (id: string) => {
    setSelectedAnnotationId(id);
    setShowL1(true);
  };

  const handleSelectLabel = (itemId: string, labelIndex: number) => {
    setSelectedItemId(itemId);
    setShowL2(true);
    setHighlightedLabel((previous) =>
      previous && previous.itemId === itemId && previous.labelIndex === labelIndex
        ? null
        : { itemId, labelIndex },
    );
  };

  const handleDeleteItem = async (itemId: string) => {
    const deleted = await deleteItem(itemId);
    if (!deleted) return;
    setSelectedItemId((previous) => (previous === itemId ? null : previous));
    setHighlightedLabel((previous) => (previous?.itemId === itemId ? null : previous));
  };

  const viewportStyle =
    geometry.height > 0
      ? { height: Math.ceil(geometry.height * scale + offset.y + 32) }
      : undefined;

  return (
    <div className="reader-workspace">
      <SelectionPanel
        selection={selection}
        parseState={parseState}
        grammarLoading={grammarLoading}
        onParse={handleParse}
        onClear={clearSelection}
        onRetryParse={handleRetryParse}
        onDismissParseError={clearParseError}
      />

      <div className="reader-layout">
        <div className="reader-main">
          <div className="layer-toolbar" role="group" aria-label="图层显隐">
            <label className="layer-toggle">
              <input
                type="checkbox"
                checked={showL1}
                onChange={(event) => setShowL1(event.target.checked)}
              />
              <span>L1 我的标注</span>
            </label>
            <label className="layer-toggle">
              <input
                type="checkbox"
                checked={showL2}
                onChange={(event) => setShowL2(event.target.checked)}
              />
              <span>L2 AI 语法</span>
            </label>
            <span className="hint">默认同时显示两层；可单独关闭。</span>
          </div>

          <div
            className="stage-viewport"
            style={viewportStyle}
            data-testid="stage-viewport"
          >
            <div
              className="reader-stage"
              ref={stageRef}
              data-testid="reader-stage"
              data-scale={scale}
              style={{
                transform: `translate(${offset.x}px, ${offset.y}px) scale(${scale})`,
                transformOrigin: 'top left',
              }}
            >
              <ArticleBodyView
                body={article.body}
                rootRef={rootRef}
                onSelectionEnd={() => captureSelection(true)}
              />
              <OverlayLayer
                geometry={geometry}
                showL1={showL1}
                showL2={showL2}
                selectedAnnotationId={selectedAnnotationId}
                highlightedLabel={highlightedLabel}
              />
            </div>
          </div>
          <p className="reader-footnote">
            正文是真实文本选区；句子和段落的位置只按 Range 实时计算，不存储像素坐标。
          </p>
        </div>

        <aside className="reader-side" aria-label="阅读与标注面板">
          <GrammarPanel
            grammar={grammar}
            body={article.body}
            parseState={parseState}
            selectedItemId={selectedItemId}
            highlightedLabel={highlightedLabel}
            deletingId={deletingId}
            deleteError={deleteError}
            onRetryGrammar={() => void retryGrammar()}
            onSelectItem={(itemId) => {
              setSelectedItemId(itemId);
              setShowL2(true);
            }}
            onSelectLabel={handleSelectLabel}
            onDeleteItem={(itemId) => void handleDeleteItem(itemId)}
            onDismissDeleteError={clearDeleteError}
          />
          <CanvasPanel
            body={article.body}
            editor={editor}
            selectedAnnotationId={selectedAnnotationId}
            activeColor={activeColor}
            canHighlightSelection={
              selection?.kind === 'sentence' || selection?.kind === 'paragraph'
            }
            onColorChange={setActiveColor}
            onCreateHighlight={handleCreateHighlight}
            onSelectAnnotation={handleSelectAnnotation}
            onDeleteAnnotation={handleDeleteAnnotation}
          />
        </aside>
      </div>
    </div>
  );
}
