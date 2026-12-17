import { readGrammarText } from '../../domain/anchor';
import type { Resource } from '../../hooks/useReaderResources';
import type { ParseState } from '../../hooks/useReaderResources';
import type { ArticleBody, GrammarItem, GrammarLayer } from '../../types';
import { grammarTagColor } from '../../ui/colors';
import type { GrammarHighlight } from './OverlayLayer';

interface GrammarPanelProps {
  grammar: Resource<GrammarLayer>;
  body: ArticleBody;
  parseState: ParseState;
  selectedItemId: string | null;
  highlightedLabel: GrammarHighlight | null;
  deletingId: string | null;
  deleteError: string | null;
  onRetryGrammar: () => void;
  onSelectItem: (itemId: string) => void;
  onSelectLabel: (itemId: string, labelIndex: number) => void;
  onDeleteItem: (itemId: string) => void;
  onDismissDeleteError: () => void;
}

function itemText(body: ArticleBody, item: GrammarItem): string {
  return readGrammarText(body, item.anchor)?.text ?? '';
}

export function GrammarPanel({
  grammar,
  body,
  parseState,
  selectedItemId,
  highlightedLabel,
  deletingId,
  deleteError,
  onRetryGrammar,
  onSelectItem,
  onSelectLabel,
  onDeleteItem,
  onDismissDeleteError,
}: GrammarPanelProps) {
  const layer = grammar.data;
  const items = layer?.items ?? [];
  const staleCount = layer?.stale_item_count ?? 0;
  const parsing = parseState.status === 'parsing';
  const deleting = deletingId !== null;

  return (
    <section className="panel grammar-panel" aria-labelledby="grammar-title">
      <div className="panel-heading">
        <div>
          <p className="eyebrow">L2 · AI 语法</p>
          <h2 id="grammar-title">语法拆解</h2>
        </div>
        <span className="badge badge--soft">{items.length} 项</span>
      </div>

      {grammar.status === 'loading' ? (
        <p className="notice notice--info" role="status">
          {layer ? '正在刷新语法标注…' : '语法标注载入中…（不影响正文与 L1 标注）'}
        </p>
      ) : null}

      {grammar.status === 'error' ? (
        <div className="notice notice--error" role="alert" tabIndex={0}>
          <p>
            {layer ? '语法标注刷新失败，已保留上次结果：' : '语法标注加载失败：'}
            {grammar.error ?? '未知错误'}
          </p>
          <div className="notice__actions">
            <button type="button" className="button" onClick={() => onRetryGrammar()}>
              重新加载语法
            </button>
          </div>
        </div>
      ) : null}

      {staleCount > 0 ? (
        <div className="notice notice--warning" role="status" tabIndex={0}>
          <p>旧拆分已失效，请重新拆分</p>
          <p className="hint">失效的旧标签不会叠加在正文上。</p>
        </div>
      ) : null}

      {deleteError ? (
        <div className="notice notice--error" role="alert" tabIndex={0}>
          <p>清除语法项失败：{deleteError}</p>
          <div className="notice__actions">
            <button type="button" className="button button--ghost" onClick={onDismissDeleteError}>
              关闭提示
            </button>
          </div>
        </div>
      ) : null}

      {!layer && grammar.status === 'loading' ? null : items.length === 0 ? (
        <p className="empty-copy">
          还没有语法拆分结果。在正文中选中整句或整段，点击「拆分语法」即可生成。
        </p>
      ) : (
        <>
          <p className="hint">
            点击标签只高亮原文，不发送请求。每条语法项带「AI 生成」标识，翻译与标签不替代原文。
          </p>
          <ul className="grammar-list" aria-label="语法拆分结果">
            {items.map((item, index) => {
              const text = itemText(body, item);
              const selected = selectedItemId === item.item_id;
              const excerpt = text.trim() || '（原文锚点已失效）';
              return (
                <li
                  key={item.item_id}
                  className={`grammar-card${selected ? ' grammar-card--selected' : ''}`}
                  data-testid="grammar-card"
                  data-item-id={item.item_id}
                  tabIndex={0}
                  aria-label={`语法项 ${index + 1}：${excerpt.slice(0, 60)}`}
                >
                  <div className="grammar-card__top">
                    <span className="ai-badge">AI 生成</span>
                    <button
                      type="button"
                      className="button button--ghost grammar-card__select"
                      onClick={() => onSelectItem(item.item_id)}
                      aria-pressed={selected}
                    >
                      {selected ? '已选中' : '选中此项'}
                    </button>
                  </div>
                  <p className="grammar-card__source" lang="en" title={text || undefined}>
                    {excerpt}
                  </p>
                  <p className="grammar-card__translation" lang="zh-CN">
                    {item.translation_zh || '暂无翻译'}
                  </p>
                  <div className="grammar-card__labels" aria-label="语法标签">
                    {item.labels.length === 0 ? (
                      <span className="muted">本项暂无语法标签</span>
                    ) : (
                      item.labels.map((label, labelIndex) => {
                        const active =
                          highlightedLabel?.itemId === item.item_id &&
                          highlightedLabel.labelIndex === labelIndex;
                        return (
                          <button
                            key={`${label.tag}-${labelIndex}`}
                            type="button"
                            className={`tag-chip${active ? ' tag-chip--active' : ''}`}
                            style={{ ['--tag-color' as string]: grammarTagColor(label.tag) }}
                            aria-pressed={active}
                            title={`在原文中高亮：${label.tag}`}
                            onClick={() => onSelectLabel(item.item_id, labelIndex)}
                          >
                            {label.tag}
                          </button>
                        );
                      })
                    )}
                  </div>
                  <div className="grammar-card__footer">
                    <span className="hint">删除后该条会被永久清除</span>
                    <button
                      type="button"
                      className="button button--danger button--small"
                      disabled={deleting || parsing}
                      onClick={() => onDeleteItem(item.item_id)}
                      aria-label={`删除语法项：${excerpt.slice(0, 28)}`}
                    >
                      {deletingId === item.item_id ? '清除中…' : '清除'}
                    </button>
                  </div>
                </li>
              );
            })}
          </ul>
        </>
      )}
    </section>
  );
}
