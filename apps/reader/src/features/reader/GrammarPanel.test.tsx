import { fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { GrammarPanel } from './GrammarPanel';
import type { Resource } from '../../hooks/useReaderResources';
import type { GrammarLayer } from '../../types';
import { clone, firstGrammarLayer, testBody } from '../../test/fixtures';

function setup(
  grammar: Resource<GrammarLayer> = {
    status: 'ready',
    data: clone(firstGrammarLayer),
    error: null,
  },
  overrides: Partial<React.ComponentProps<typeof GrammarPanel>> = {},
) {
  const props: React.ComponentProps<typeof GrammarPanel> = {
    grammar,
    body: testBody,
    parseState: { status: 'idle', error: null, target: null },
    selectedItemId: null,
    highlightedLabel: null,
    deletingId: null,
    deleteError: null,
    onRetryGrammar: vi.fn(),
    onSelectItem: vi.fn(),
    onSelectLabel: vi.fn(),
    onDeleteItem: vi.fn(),
    onDismissDeleteError: vi.fn(),
    ...overrides,
  };
  return { props, ...render(<GrammarPanel {...props} />) };
}

describe('GrammarPanel', () => {
  it('renders source rebuilt from the body, translation, text-labeled tags, AI badge', () => {
    const { props } = setup();
    const card = screen.getByTestId('grammar-card');
    expect(card).toHaveAttribute('data-item-id', 'g1');
    expect(within(card).getByText('AI 生成')).toBeInTheDocument();
    expect(within(card).getByText('Alpha one jumps over.Beta two is here.')).toBeInTheDocument();
    expect(within(card).getByText('第一项翻译')).toBeInTheDocument();
    expect(card.getAttribute('aria-label')).toMatch(/语法项 1/);
    expect(card.tabIndex).toBe(0);

    const labels = within(card).getByLabelText('语法标签');
    expect(within(labels).getAllByRole('button').map((button) => button.textContent)).toEqual([
      '主语',
      '谓语',
      '宾语',
    ]);
    // Tags are real text, not color-only indicators.
    const subject = within(card).getByRole('button', { name: '主语' });
    expect(subject).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(subject);
    expect(props.onSelectLabel).toHaveBeenCalledWith('g1', 0);

    fireEvent.click(within(card).getByRole('button', { name: '选中此项' }));
    expect(props.onSelectItem).toHaveBeenCalledWith('g1');
    fireEvent.click(within(card).getByRole('button', { name: /删除语法项/ }));
    expect(props.onDeleteItem).toHaveBeenCalledWith('g1');
  });

  it('uses a pressed state for the selected item and highlighted label', () => {
    setup(
      { status: 'ready', data: clone(firstGrammarLayer), error: null },
      { selectedItemId: 'g1', highlightedLabel: { itemId: 'g1', labelIndex: 1 } },
    );
    expect(screen.getByRole('button', { name: '已选中' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: '谓语' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: '主语' })).toHaveAttribute('aria-pressed', 'false');
  });

  it('shows stale copy when stale_item_count > 0 and never puts a stale tag on items', () => {
    const layer = clone(firstGrammarLayer);
    layer.stale_item_count = 2;
    setup({ status: 'ready', data: layer, error: null });
    expect(screen.getByRole('status')).toHaveTextContent('旧拆分已失效，请重新拆分');
    expect(screen.getByText('失效的旧标签不会叠加在正文上。')).toBeInTheDocument();
    const card = screen.getByTestId('grammar-card');
    expect(within(card).queryByText(/失效|stale/i)).not.toBeInTheDocument();
    expect(within(card).getByText('AI 生成')).toBeInTheDocument();
  });

  it('keeps old translations and tags when a refresh fails and offers a retry button', () => {
    const { props } = setup({
      status: 'error',
      data: clone(firstGrammarLayer),
      error: '网络暂时不可用。',
    });
    const alert = screen.getByRole('alert');
    expect(alert).toHaveAttribute('tabindex', '0');
    expect(alert).toHaveTextContent('语法标注刷新失败，已保留上次结果：网络暂时不可用。');
    expect(screen.getByText('第一项翻译')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '主语' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '重新加载语法' }));
    expect(props.onRetryGrammar).toHaveBeenCalledTimes(1);
  });

  it('shows a load error when there was no previous layer, and keeps loading distinct from empty', () => {
    const first = setup({ status: 'error', data: null, error: '无法连接。' });
    expect(screen.getByRole('alert')).toHaveTextContent('语法标注加载失败：无法连接。');
    expect(screen.getByRole('button', { name: '重新加载语法' })).toBeInTheDocument();
    first.unmount();

    setup({ status: 'loading', data: null, error: null });
    expect(screen.getByRole('status')).toHaveTextContent('语法标注载入中');
    expect(screen.queryByText(/还没有语法拆分结果/)).not.toBeInTheDocument();
  });

  it('disables deleting during parsing and shows the per-item deleting copy', () => {
    setup(
      { status: 'ready', data: clone(firstGrammarLayer), error: null },
      {
        parseState: {
          status: 'parsing',
          error: null,
          target: {
            kind: 'sentence',
            anchor: firstGrammarLayer.items[0].anchor,
            text: 'x',
            wasWhole: true,
          },
        },
        deletingId: 'g1',
      },
    );
    const button = screen.getByRole('button', { name: /删除语法项/ });
    expect(button).toBeDisabled();
    expect(button).toHaveTextContent('清除中…');
  });

  it('keeps delete errors keyboard reachable and dismissible', () => {
    const { props } = setup(
      { status: 'ready', data: clone(firstGrammarLayer), error: null },
      { deleteError: '服务器拒绝删除。' },
    );
    const alert = screen.getByRole('alert');
    expect(alert).toHaveAttribute('tabindex', '0');
    expect(alert).toHaveTextContent('清除语法项失败：服务器拒绝删除。');
    fireEvent.click(screen.getByRole('button', { name: '关闭提示' }));
    expect(props.onDismissDeleteError).toHaveBeenCalledTimes(1);
  });
});
