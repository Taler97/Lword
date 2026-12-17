import { MAX_SCALE, MIN_SCALE, readOffset, readScale, withOffset, withScale } from '../../domain/viewState';
import type { CanvasEditor } from '../../hooks/useCanvasEditor';
import type { ArticleBody, CanvasColor } from '../../types';
import { CANVAS_COLORS, CANVAS_COLOR_LABELS } from '../../ui/colors';
import { describeAnnotation, shortAnnotationDescription } from './annotationText';

interface CanvasPanelProps {
  body: ArticleBody;
  editor: CanvasEditor;
  selectedAnnotationId: string | null;
  activeColor: CanvasColor;
  canHighlightSelection: boolean;
  onColorChange: (color: CanvasColor) => void;
  onCreateHighlight: () => void;
  onSelectAnnotation: (id: string) => void;
  onDeleteAnnotation: (id: string) => void;
}

const SAVE_STATUS_TEXT = {
  idle: '已与服务器同步',
  dirty: '有未保存的更改（将自动保存）',
  saving: '正在保存…',
  saved: '已保存',
  error: '上次保存失败，本地草稿已保留。',
  conflict: '自动保存已暂停（版本冲突）',
} as const;

export function CanvasPanel({
  body,
  editor,
  selectedAnnotationId,
  activeColor,
  canHighlightSelection,
  onColorChange,
  onCreateHighlight,
  onSelectAnnotation,
  onDeleteAnnotation,
}: CanvasPanelProps) {
  const { state } = editor;
  const annotations = state.draft.annotations.items;
  const view = state.draft.view_state;
  const scale = readScale(view);
  const offset = readOffset(view);
  const hasCustomView = scale !== 1 || offset.x !== 0 || offset.y !== 0;

  const changeScale = (next: number) => {
    editor.setViewState(withScale(view, next));
  };
  const pan = (dx: number, dy: number) => {
    editor.setViewState(withOffset(view, { x: offset.x + dx, y: offset.y + dy }));
  };
  const resetView = () => {
    editor.setViewState(withScale(withOffset(view, { x: 0, y: 0 }), 1));
  };

  return (
    <section className="panel canvas-panel" aria-labelledby="canvas-title">
      <div className="panel-heading">
        <div>
          <p className="eyebrow">L1 · 本地</p>
          <h2 id="canvas-title">我的标注</h2>
        </div>
        <span className="badge badge--soft">{annotations.length} 项</span>
      </div>

      <p className="hint">
        在正文选中整句或整段后创建高亮；标注与语法拆分各自保存，互不触发。
      </p>

      <div className="canvas-create">
        <label htmlFor="canvas-color" className="field-label">
          高亮颜色
        </label>
        <select
          id="canvas-color"
          value={activeColor}
          onChange={(event) => onColorChange(event.target.value as CanvasColor)}
        >
          {CANVAS_COLORS.map((color) => (
            <option key={color} value={color}>
              {CANVAS_COLOR_LABELS[color]}
            </option>
          ))}
        </select>
        <button
          type="button"
          className="button button--primary"
          onClick={onCreateHighlight}
          disabled={!canHighlightSelection}
          title={canHighlightSelection ? '为当前整句/整段创建高亮' : '先在正文选中整句或整段'}
        >
          高亮所选
        </button>
      </div>
      {!canHighlightSelection ? (
        <p className="hint">先在正文里选择同一句或同一段；跨段选区不能创建标注。</p>
      ) : null}

      <div className="save-area">
        <div className="save-area__heading">
          <h3>保存</h3>
          <span className="badge badge--soft" data-testid="canvas-version">
            画布版本 v{state.baseVersion}
          </span>
        </div>
        <p className="save-status" data-testid="save-status" role="status" aria-live="polite">
          {SAVE_STATUS_TEXT[state.phase]}
        </p>

        {state.phase === 'conflict' && state.conflict ? (
          <div
            className="notice notice--conflict"
            role="alert"
            tabIndex={0}
            data-testid="canvas-conflict"
          >
            <p>检测到服务端有更新，自动保存已暂停。本地草稿已保留。</p>
            <p className="hint">
              服务端版本 v{state.conflict.canvas_version}。请选择载入服务端版本，或明确用本地草稿覆盖。
            </p>
            <div className="notice__actions">
              <button type="button" className="button" onClick={() => editor.loadServerVersion()}>
                载入服务端版本（丢弃本地）
              </button>
              <button
                type="button"
                className="button button--danger"
                onClick={() => editor.overwriteWithLocal()}
              >
                明确以本地覆盖
              </button>
            </div>
          </div>
        ) : null}

        {state.phase === 'error' && state.error ? (
          <div className="notice notice--error" role="alert" tabIndex={0}>
            <p>{state.error}</p>
            <div className="notice__actions">
              <button type="button" className="button" onClick={() => editor.retrySave()}>
                重试保存
              </button>
            </div>
          </div>
        ) : null}
      </div>

      <div className="button-row">
        <button
          type="button"
          className="button"
          onClick={() => editor.undo()}
          disabled={!editor.canUndo}
        >
          撤销
        </button>
        <button
          type="button"
          className="button"
          onClick={() => editor.redo()}
          disabled={!editor.canRedo}
        >
          重做
        </button>
        <span className="hint">撤销/重做覆盖标注与视图更改。</span>
      </div>

      <div className="view-controls">
        <div className="view-controls__heading">
          <h3>视图</h3>
          <span className="view-scale" data-testid="view-scale">
            {Math.round(scale * 100)}%
          </span>
        </div>
        <div className="button-row">
          <button
            type="button"
            className="button button--small"
            onClick={() => changeScale(scale - 0.25)}
            disabled={scale <= MIN_SCALE}
            aria-label="缩小"
          >
            −
          </button>
          <button type="button" className="button button--small" onClick={resetView} disabled={!hasCustomView}>
            重置视图
          </button>
          <button
            type="button"
            className="button button--small"
            onClick={() => changeScale(scale + 0.25)}
            disabled={scale >= MAX_SCALE}
            aria-label="放大"
          >
            +
          </button>
        </div>
        <div className="button-row button-row--pan">
          <button type="button" className="button button--small" onClick={() => pan(-40, 0)}>
            左移
          </button>
          <button type="button" className="button button--small" onClick={() => pan(0, -40)}>
            上移
          </button>
          <button type="button" className="button button--small" onClick={() => pan(0, 40)}>
            下移
          </button>
          <button type="button" className="button button--small" onClick={() => pan(40, 0)}>
            右移
          </button>
        </div>
        <p className="hint">
          缩放范围 {Math.round(MIN_SCALE * 100)}%–{Math.round(MAX_SCALE * 100)}%；平移与缩放属于画布，会自动保存。
        </p>
      </div>

      <div className="annotations-section">
        <h3>标注列表</h3>
        {annotations.length === 0 ? (
          <p className="empty-copy">还没有标注。选择正文中的整句或整段，再点「高亮所选」。</p>
        ) : (
          <ul className="annotation-list" aria-label="标注列表">
            {annotations.map((annotation) => {
              const selected = selectedAnnotationId === annotation.id;
              const summary = shortAnnotationDescription(body, annotation);
              const fullSummary = describeAnnotation(body, annotation);
              return (
                <li
                  key={annotation.id}
                  className={`annotation-item${selected ? ' annotation-item--selected' : ''}`}
                >
                  <button
                    type="button"
                    className="annotation-select"
                    aria-pressed={selected}
                    title={fullSummary}
                    onClick={() => onSelectAnnotation(annotation.id)}
                  >
                    <span className={`color-dot color-dot--${annotation.color}`} aria-hidden="true" />
                    <span>{summary}</span>
                  </button>
                  <button
                    type="button"
                    className="button button--ghost button--small"
                    onClick={() => onDeleteAnnotation(annotation.id)}
                    aria-label={`删除标注：${summary}`}
                  >
                    删除
                  </button>
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </section>
  );
}
