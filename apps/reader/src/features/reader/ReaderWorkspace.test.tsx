import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { SessionProvider } from '../../session';
import { ReaderWorkspace } from './ReaderWorkspace';
import { baseCanvas, clone, testArticle } from '../../test/fixtures';

const noop = vi.fn(async () => {});

beforeEach(() => {
  window.sessionStorage.setItem('retain_reader.access_token', 'hook-test-token');
});

function renderWorkspace(
  overrides: Partial<React.ComponentProps<typeof ReaderWorkspace>> = {},
) {
  const props: React.ComponentProps<typeof ReaderWorkspace> = {
    article: testArticle,
    initialCanvas: clone(baseCanvas),
    grammar: { status: 'error', data: null, error: '语法服务不可用。' },
    parseState: { status: 'idle', error: null, target: null },
    deletingId: null,
    deleteError: null,
    retryGrammar: noop,
    requestParse: noop,
    retryParse: noop,
    clearParseError: vi.fn(),
    clearDeleteError: vi.fn(),
    deleteItem: vi.fn(async () => true),
    ...overrides,
  };
  return {
    props,
    ...render(
      <SessionProvider>
        <ReaderWorkspace {...props} />
      </SessionProvider>,
    ),
  };
}

describe('ReaderWorkspace', () => {
  it('still shows real L0 paragraphs/sentences and usable L1 when grammar loading fails', () => {
    renderWorkspace();
    expect(screen.getByText('Alpha one jumps over.')).toBeInTheDocument();
    expect(document.querySelectorAll('[data-para]')).toHaveLength(2);
    expect(document.querySelectorAll('[data-sentence]')).toHaveLength(3);
    expect(document.querySelectorAll('[data-l0-body]')).toHaveLength(3);
    expect(document.querySelector('[data-para="0"]')).toContainElement(
      screen.getByText('Beta two is here.'),
    );

    expect(screen.getByRole('alert')).toHaveTextContent('语法标注加载失败');
    expect(screen.getByRole('button', { name: '重新加载语法' })).toBeEnabled();
    expect(screen.getByTestId('l1-overlay')).toBeInTheDocument();
    // The empty L2 SVG may exist, but a failed grammar load must contribute no
    // grammar shapes on top of the still-readable text.
    expect(
      screen.getByTestId('l2-overlay').querySelectorAll('[data-item-id]'),
    ).toHaveLength(0);
    // L1's local save state is still ready and normal when L2 failed.
    expect(screen.getByTestId('save-status')).toHaveTextContent('已与服务器同步');
    expect(screen.getByTestId('canvas-version')).toHaveTextContent('画布版本 v3');
    expect(screen.getByRole('button', { name: '高亮所选' })).toBeDisabled();
  });

  it('shows both overlays by default and hides them independently', () => {
    renderWorkspace({
      grammar: {
        status: 'ready',
        data: {
          version: 1,
          parser_version: 'p',
          items: [],
          stale_item_count: 0,
        },
        error: null,
      },
    });
    const l1 = screen.getByRole('checkbox', { name: 'L1 我的标注' });
    const l2 = screen.getByRole('checkbox', { name: 'L2 AI 语法' });
    expect(l1).toBeChecked();
    expect(l2).toBeChecked();
    expect(screen.getByTestId('l1-overlay')).toBeInTheDocument();
    expect(screen.getByTestId('l2-overlay')).toBeInTheDocument();

    fireEvent.click(l1);
    expect(l1).not.toBeChecked();
    expect(screen.queryByTestId('l1-overlay')).not.toBeInTheDocument();
    expect(screen.getByTestId('l2-overlay')).toBeInTheDocument();

    fireEvent.click(l2);
    expect(screen.queryByTestId('l2-overlay')).not.toBeInTheDocument();
  });

  it('renders both layer panels for keyboard and assistive-technology users', () => {
    renderWorkspace();
    expect(screen.getByRole('heading', { level: 2, name: '语法拆解' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 2, name: '我的标注' })).toBeInTheDocument();
  });
});
