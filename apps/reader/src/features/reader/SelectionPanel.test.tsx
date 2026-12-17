import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { SelectionPanel } from './SelectionPanel';
import type { NormalizedSelection } from '../../domain/anchor';
import { firstParagraphAnchor } from '../../test/fixtures';

const sentenceSelection: NormalizedSelection = {
  kind: 'sentence',
  anchor: {
    start: { para_idx: 0, sentence_idx: 0, offset: 0 },
    end: { para_idx: 0, sentence_idx: 0, offset: 21 },
  },
  text: 'Alpha one jumps over.',
  wasWhole: false,
};

const paragraphSelection: NormalizedSelection = {
  kind: 'paragraph',
  anchor: firstParagraphAnchor,
  text: 'Alpha one jumps over.Beta two is here.',
  wasWhole: true,
};

function setup(overrides: Partial<React.ComponentProps<typeof SelectionPanel>> = {}) {
  const props: React.ComponentProps<typeof SelectionPanel> = {
    selection: sentenceSelection,
    parseState: { status: 'idle', error: null, target: null },
    grammarLoading: false,
    onParse: vi.fn(),
    onClear: vi.fn(),
    onRetryParse: vi.fn(),
    onDismissParseError: vi.fn(),
    ...overrides,
  };
  return { props, view: render(<SelectionPanel {...props} />) };
}

describe('SelectionPanel', () => {
  it('shows an auto-expanded sentence and its exact text/count, then offers a parse button', () => {
    const { props } = setup();
    expect(screen.getByText('整句')).toBeInTheDocument();
    expect(screen.getByText(/已自动扩展为整句/)).toBeInTheDocument();
    expect(screen.getByText('21 / 2000 字符')).toBeInTheDocument();
    expect(screen.getByText('Alpha one jumps over.')).toBeInTheDocument();
    const parse = screen.getByRole('button', { name: '拆分语法' });
    expect(parse).toBeEnabled();
    expect(parse).toHaveAttribute('aria-busy', 'false');
    fireEvent.click(parse);
    expect(props.onParse).toHaveBeenCalledTimes(1);
  });

  it('labels a whole paragraph and says that whitespace is not invented', () => {
    setup({ selection: paragraphSelection });
    expect(screen.getByText('整段')).toBeInTheDocument();
    expect(screen.getByText(/已选择整段/)).toBeInTheDocument();
    expect(screen.getByText(/文本不额外加空格或裁剪/)).toBeInTheDocument();
    expect(screen.getByText('Alpha one jumps over.Beta two is here.')).toBeInTheDocument();
  });

  it('disables parsing and shows 拆分中… while a parse is in flight', () => {
    const { props } = setup({
      parseState: { status: 'parsing', error: null, target: sentenceSelection },
    });
    const button = screen.getByRole('button', { name: '拆分中…' });
    expect(button).toBeDisabled();
    expect(button).toHaveAttribute('aria-busy', 'true');
    expect(screen.getByRole('button', { name: '清除选择' })).toBeDisabled();
    expect(screen.getByRole('status')).toHaveTextContent(/正在分析选区（最多 30 秒）/);
    expect(screen.getByRole('status')).toHaveTextContent(/旧语法标注会保留/);
    fireEvent.click(button);
    expect(props.onParse).not.toHaveBeenCalled();
  });

  it('disables parsing while the grammar layer is still loading', () => {
    setup({ grammarLoading: true });
    expect(screen.getByRole('button', { name: '拆分语法' })).toBeDisabled();
    expect(screen.getByText('语法层载入中，完成后即可拆分。')).toBeInTheDocument();
  });

  it('shows a cross-paragraph prompt instead of a parse action', () => {
    const { props } = setup({
      selection: {
        kind: 'cross-paragraph',
        message: '暂不支持跨段推理，请只选择同一段内的一整句或整段。',
      },
    });
    expect(screen.getByRole('status')).toHaveTextContent('跨段');
    expect(screen.queryByRole('button', { name: '拆分语法' })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '清除选择' }));
    expect(props.onClear).toHaveBeenCalledTimes(1);
  });

  it('keeps old L2 visible when parse fails, offers retry, and dismisses the alert', () => {
    const { props } = setup({
      parseState: {
        status: 'error',
        error: '模型暂时不可用，请稍后再试。',
        target: sentenceSelection,
      },
    });
    const alert = screen.getByRole('alert');
    expect(alert).toHaveAttribute('tabindex', '0');
    expect(alert).toHaveTextContent('模型暂时不可用');
    // The old grammar layer's translations are owned by GrammarPanel; here the
    // selection/error area still allows a retry without clearing the selection.
    expect(screen.getByText('Alpha one jumps over.')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '重试拆分' }));
    expect(props.onRetryParse).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole('button', { name: '关闭提示' }));
    expect(props.onDismissParseError).toHaveBeenCalledTimes(1);
  });

  it('hides retry when the error has no saved target', () => {
    setup({
      parseState: { status: 'error', error: '选区为空。', target: null },
    });
    expect(screen.getByRole('alert')).toHaveTextContent('选区为空');
    expect(screen.queryByRole('button', { name: '重试拆分' })).not.toBeInTheDocument();
  });
});
