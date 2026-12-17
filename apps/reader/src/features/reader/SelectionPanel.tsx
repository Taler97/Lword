import type { NormalizedSelection } from '../../domain/anchor';
import type { ParseState } from '../../hooks/useReaderResources';

interface SelectionPanelProps {
  selection: NormalizedSelection | null;
  parseState: ParseState;
  grammarLoading: boolean;
  onParse: () => void;
  onClear: () => void;
  onRetryParse: () => void;
  onDismissParseError: () => void;
}

const SCOPE_LABELS = {
  sentence: '整句',
  paragraph: '整段',
} as const;

export function SelectionPanel({
  selection,
  parseState,
  grammarLoading,
  onParse,
  onClear,
  onRetryParse,
  onDismissParseError,
}: SelectionPanelProps) {
  const parsing = parseState.status === 'parsing';
  const normalized = selection && (selection.kind === 'sentence' || selection.kind === 'paragraph')
    ? selection
    : null;
  const cross = selection?.kind === 'cross-paragraph' ? selection : null;

  return (
    <section className="panel selection-panel" aria-labelledby="selection-title">
      <div className="panel-heading">
        <div>
          <p className="eyebrow">选区</p>
          <h2 id="selection-title">选中文字，再拆分语法</h2>
        </div>
        {normalized ? (
          <span className="badge badge--accent">{SCOPE_LABELS[normalized.kind]}</span>
        ) : null}
      </div>

      {!selection ? (
        <p className="hint">
          在正文中拖动选择：同一句内自动扩为整句，同一段多句自动扩为整段。不会自动请求 AI。
        </p>
      ) : null}

      {cross ? (
        <div className="notice notice--warning" role="status" tabIndex={0}>
          <p>{cross.message}</p>
          <div className="notice__actions">
            <button type="button" className="button" onClick={onClear}>
              清除选择
            </button>
          </div>
        </div>
      ) : null}

      {normalized ? (
        <>
          <p className="hint">
            {normalized.wasWhole
              ? `已选择${SCOPE_LABELS[normalized.kind]}。`
              : `已自动扩展为${SCOPE_LABELS[normalized.kind]}。`}
            {normalized.kind === 'paragraph'
              ? ' 整段会按句分别高亮语法范围；文本不额外加空格或裁剪。'
              : ' 发送的文本从正文锚点原样重建。'}
          </p>
          <p className="selection-count">{normalized.text.length} / 2000 字符</p>
          <p className="selection-preview" lang="en">
            {normalized.text}
          </p>
          <div className="button-row">
            <button
              type="button"
              className="button button--primary"
              onClick={onParse}
              disabled={parsing || grammarLoading}
              aria-busy={parsing}
            >
              {parsing ? '拆分中…' : '拆分语法'}
            </button>
            <button type="button" className="button" onClick={onClear} disabled={parsing}>
              清除选择
            </button>
          </div>
          {parseState.status === 'idle' && grammarLoading ? (
            <p className="hint">语法层载入中，完成后即可拆分。</p>
          ) : null}
        </>
      ) : null}

      {parsing ? (
        <p className="notice notice--info" role="status">
          正在分析选区（最多 30 秒）。旧语法标注会保留到新结果返回。
        </p>
      ) : null}

      {parseState.status === 'error' && parseState.error ? (
        <div className="notice notice--error" role="alert" tabIndex={0}>
          <p>{parseState.error}</p>
          <div className="notice__actions">
            {parseState.target ? (
              <button type="button" className="button" onClick={onRetryParse}>
                重试拆分
              </button>
            ) : null}
            <button type="button" className="button button--ghost" onClick={onDismissParseError}>
              关闭提示
            </button>
          </div>
        </div>
      ) : null}
    </section>
  );
}
