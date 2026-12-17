import { expect, test, type Page } from '@playwright/test';
import {
  clone,
  firstGrammarItem,
  firstGrammarLayer,
  firstParagraphAnchor,
  firstSentenceAnchor,
  testArticle,
} from '../src/test/fixtures';
import type { GrammarAnchor, GrammarItem, GrammarLayer } from '../src/types';
import {
  E2E_EMAIL,
  E2E_PASSWORD,
  E2E_TOKEN,
  MockReadBackend,
} from './mockBackend';

const TOKEN_KEY = 'retain_reader.access_token';
const USER_KEY = 'retain_reader.user';

function grammarLayer(
  itemId: string,
  anchor: GrammarAnchor,
  translation: string,
  labels: GrammarItem['labels'],
): GrammarLayer {
  return {
    version: firstGrammarLayer.version,
    parser_version: 'parser-e2e',
    stale_item_count: 0,
    items: [
      {
        ...clone(firstGrammarItem),
        item_id: itemId,
        anchor: clone(anchor),
        text_hash: `hash-${itemId}`,
        parser_version: 'parser-e2e',
        translation_zh: translation,
        labels: clone(labels),
      },
    ],
  };
}

function sentenceLayer(): GrammarLayer {
  return grammarLayer('g2', firstSentenceAnchor, '整句新翻译', [
    { tag: '主语', start: 0, end: 5 },
    { tag: '谓语', start: 10, end: 15 },
  ]);
}

function paragraphLayer(): GrammarLayer {
  return grammarLayer(
    'g3',
    firstParagraphAnchor,
    '重试成功翻译',
    firstGrammarItem.labels,
  );
}

async function seedSession(page: Page): Promise<void> {
  await page.addInitScript(
    ({
      tokenKey,
      userKey,
      token,
      user,
    }: {
      tokenKey: string;
      userKey: string;
      token: string;
      user: string;
    }) => {
      window.sessionStorage.setItem(tokenKey, token);
      window.sessionStorage.setItem(userKey, user);
    },
    {
      tokenKey: TOKEN_KEY,
      userKey: USER_KEY,
      token: E2E_TOKEN,
      user: JSON.stringify({
        user_id: 'e2e-reader',
        email: E2E_EMAIL,
        nickname: 'E2E Reader',
      }),
    },
  );
}

async function openArticle(page: Page, backend: MockReadBackend): Promise<void> {
  await seedSession(page);
  await backend.install(page);
  await page.goto(`/reader/articles/${testArticle.article_uid}`);
  await expect(
    page.getByRole('heading', { name: testArticle.title }),
  ).toBeVisible();
  await expect(page.getByTestId('grammar-card')).toContainText('第一项翻译');
}

async function selectByDom(
  page: Page,
  spec: {
    startPara: number;
    startSentence: number;
    startOffset: number;
    endPara: number;
    endSentence: number;
    endOffset: number | null;
  },
): Promise<void> {
  await page.evaluate((selectionSpec) => {
    const textNodeFor = (para: number, sentence: number): Text => {
      const body = document.querySelector(
        `[data-para="${para}"] [data-sentence="${sentence}"] [data-l0-body]`,
      );
      const node = body?.firstChild;
      if (!(node instanceof Text)) {
        throw new Error(`Missing L0 text node for ${para}:${sentence}`);
      }
      return node;
    };
    const start = textNodeFor(selectionSpec.startPara, selectionSpec.startSentence);
    const end = textNodeFor(selectionSpec.endPara, selectionSpec.endSentence);
    const range = document.createRange();
    range.setStart(start, selectionSpec.startOffset);
    range.setEnd(end, selectionSpec.endOffset ?? end.length);
    const selection = window.getSelection();
    if (!selection) throw new Error('The browser has no Selection object.');
    selection.removeAllRanges();
    selection.addRange(range);
    // React listens to the native selectionchange event; dispatching it here
    // also makes the assertion deterministic when no real pointer was used.
    document.dispatchEvent(new Event('selectionchange'));
  }, spec);
}

/**
 * A real mouse drag inside one sentence. The test does not rely on guessing
 * text geometry: the drag endpoints come from the native Range rectangles.
 */
async function dragWithinSentence(
  page: Page,
  para: number,
  sentence: number,
  start: number,
  end: number,
): Promise<void> {
  const sentenceLocator = page.locator(
    `[data-para="${para}"] [data-sentence="${sentence}"]`,
  );
  await sentenceLocator.scrollIntoViewIfNeeded();
  const points = await sentenceLocator.evaluate(
    (element, offsets) => {
      const node = element.querySelector('[data-l0-body]')?.firstChild;
      if (!(node instanceof Text)) throw new Error('Missing sentence text node');
      const range = document.createRange();
      range.setStart(node, offsets.start);
      range.setEnd(node, offsets.end);
      const rects = Array.from(range.getClientRects()).filter(
        (rect) => rect.width > 0 && rect.height > 0,
      );
      if (rects.length === 0) throw new Error('Selection range has no rectangles');
      const first = rects[0];
      const last = rects[rects.length - 1];
      return {
        from: { x: first.left + 2, y: first.top + first.height / 2 },
        to: { x: last.right - 2, y: last.top + last.height / 2 },
      };
    },
    { start, end },
  );
  await page.mouse.move(points.from.x, points.from.y);
  await page.mouse.down();
  await page.mouse.move(points.to.x, points.to.y, { steps: 10 });
  await page.mouse.up();
}

interface OverlayMeasure {
  l1Delta: number;
  l2Delta: number;
  scale: string | null;
  fontSize: string;
  l1RectCount: number;
}

/**
 * Compare rendered overlay shape boxes with fresh native Range boxes in the
 * same viewport coordinate space. If the geometry code stored stale pixel
 * positions, this delta becomes large after zoom, resize or font reflow.
 */
async function measureOverlays(page: Page): Promise<OverlayMeasure> {
  return page.evaluate(() => {
    const missing = 9999;
    const stage = document.querySelector<HTMLElement>(
      '[data-testid="reader-stage"]',
    );
    const sentence = document.querySelector<HTMLElement>(
      '[data-para="0"] [data-sentence="0"] [data-l0-body]',
    );
    const secondSentence = document.querySelector<HTMLElement>(
      '[data-para="0"] [data-sentence="1"] [data-l0-body]',
    );
    const sentenceNode = sentence?.firstChild;
    const secondNode = secondSentence?.firstChild;
    if (
      !stage ||
      !sentence ||
      !secondSentence ||
      !(sentenceNode instanceof Text) ||
      !(secondNode instanceof Text)
    ) {
      return {
        l1Delta: missing,
        l2Delta: missing,
        scale: null,
        fontSize: '',
        l1RectCount: 0,
      };
    }

    const sentenceRange = document.createRange();
    sentenceRange.setStart(sentenceNode, 0);
    sentenceRange.setEnd(sentenceNode, sentenceNode.length);
    const expectedL1 = sentenceRange.getBoundingClientRect();
    const l1Shapes = Array.from(
      document.querySelectorAll<SVGRectElement>(
        '[data-testid="l1-overlay"] [data-annotation-id]',
      ),
    )
      .map((element) => element.getBoundingClientRect())
      .filter((rect) => rect.width > 0 && rect.height > 0);
    let l1Delta = missing;
    if (l1Shapes.length > 0) {
      const union = l1Shapes.reduce(
        (bounds, rect) => ({
          left: Math.min(bounds.left, rect.left),
          top: Math.min(bounds.top, rect.top),
          right: Math.max(bounds.right, rect.right),
          bottom: Math.max(bounds.bottom, rect.bottom),
        }),
        {
          left: Number.POSITIVE_INFINITY,
          top: Number.POSITIVE_INFINITY,
          right: Number.NEGATIVE_INFINITY,
          bottom: Number.NEGATIVE_INFINITY,
        },
      );
      l1Delta = Math.max(
        Math.abs(union.left - expectedL1.left),
        Math.abs(union.top - expectedL1.top),
        Math.abs(union.right - expectedL1.right),
        Math.abs(union.bottom - expectedL1.bottom),
      );
    }

    const twoShape = document.querySelector<SVGRectElement>(
      '[data-testid="l2-overlay"] [data-item-id="g1"][data-label-index="2"]',
    );
    let l2Delta = missing;
    if (twoShape) {
      const twoRange = document.createRange();
      twoRange.setStart(secondNode, 5);
      twoRange.setEnd(secondNode, 8);
      const expected = twoRange.getBoundingClientRect();
      const actual = twoShape.getBoundingClientRect();
      l2Delta = Math.max(
        Math.abs(expected.left - actual.left),
        Math.abs(expected.top - actual.top),
        Math.abs(expected.right - actual.right),
        Math.abs(expected.bottom - actual.bottom),
      );
    }

    return {
      l1Delta,
      l2Delta,
      scale: stage.getAttribute('data-scale'),
      fontSize: getComputedStyle(sentence).fontSize,
      l1RectCount: l1Shapes.length,
    };
  });
}

async function expectOverlaysAligned(page: Page): Promise<void> {
  await expect
    .poll(
      async () => {
        const measured = await measureOverlays(page);
        return Math.max(measured.l1Delta, measured.l2Delta);
      },
      { timeout: 8_000 },
    )
    .toBeLessThan(2.5);
}

async function setNavigationMarker(page: Page): Promise<void> {
  await page.evaluate(() => {
    (window as unknown as { __readerNoReload?: boolean }).__readerNoReload = true;
  });
}

async function hasNavigationMarker(page: Page): Promise<boolean> {
  return page.evaluate(
    () =>
      (window as unknown as { __readerNoReload?: boolean }).__readerNoReload ===
      true,
  );
}

test('logs in, lists articles and navigates with native History (no automatic parse or canvas write)', async ({
  page,
}) => {
  const backend = new MockReadBackend();
  await backend.install(page);

  await page.goto('/reader/');
  await expect(page).toHaveURL(/\/reader\/login\?next=%2Freader%2F$/);
  await expect(page.getByRole('heading', { name: '登录阅读画布' })).toBeVisible();
  expect(backend.requests.filter((request) => request.path.startsWith('/read/'))).toHaveLength(
    0,
  );

  await page.getByLabel('邮箱').fill(E2E_EMAIL);
  await page.getByLabel('密码').fill(E2E_PASSWORD);
  await page.getByRole('button', { name: '登录', exact: true }).click();

  await expect(page).toHaveURL(/\/reader\/$/);
  await expect(page.getByRole('heading', { name: '阅读文章' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'A Small Article' })).toBeVisible();
  await expect(page.getByText('等级 B1', { exact: true })).toBeVisible();
  await expect(page.getByText('词数 9', { exact: true })).toBeVisible();
  await expect(page.getByText('可读性 moderate', { exact: true })).toBeVisible();
  await expect(page.getByText('已画布', { exact: true })).toBeVisible();
  expect(await page.evaluate((key) => window.sessionStorage.getItem(key), TOKEN_KEY)).toBe(
    E2E_TOKEN,
  );
  expect(
    await page.evaluate((key) => window.localStorage.getItem(key), TOKEN_KEY),
  ).toBeNull();

  const loginRequest = backend.requests.find(
    (request) => request.path === '/auth/login' && request.method === 'POST',
  );
  expect(loginRequest?.body).toMatchObject({
    email: E2E_EMAIL,
    password: E2E_PASSWORD,
  });

  await setNavigationMarker(page);
  await page.getByRole('link', { name: /A Small Article/ }).click();
  await expect(page).toHaveURL(/\/reader\/articles\/a1$/);
  await expect(
    page.getByRole('heading', { name: 'A Small Article' }),
  ).toBeVisible();
  await expect(page.getByTestId('grammar-card')).toContainText('第一项翻译');
  expect(await hasNavigationMarker(page)).toBe(true);

  expect(await page.locator('[data-para]').count()).toBe(2);
  expect(await page.locator('[data-para] [data-sentence]').count()).toBe(3);
  expect(await page.locator('[data-para] [data-sentence] [data-l0-body]').allTextContents()).toEqual([
    'Alpha one jumps over.',
    'Beta two is here.',
    'Gamma three is last.',
  ]);
  await expect(page.getByTestId('l1-overlay')).toHaveCount(1);
  await expect(page.getByTestId('l2-overlay')).toHaveCount(1);

  expect(backend.requestsFor('POST', '/grammar/parse')).toHaveLength(0);
  expect(backend.requestsFor('PUT', '/canvas')).toHaveLength(0);
  expect(backend.requests).toEqual(
    expect.arrayContaining([
      expect.objectContaining({ method: 'GET', path: '/read/articles/a1' }),
      expect.objectContaining({ method: 'GET', path: '/read/articles/a1/canvas' }),
      expect.objectContaining({ method: 'GET', path: '/read/articles/a1/grammar' }),
    ]),
  );
  const readRequests = backend.requests.filter((request) =>
    request.path.startsWith('/read/'),
  );
  expect(readRequests.length).toBeGreaterThan(0);
  for (const request of readRequests) {
    expect(request.authorization).toBe(`Bearer ${E2E_TOKEN}`);
  }

  await page.getByRole('link', { name: /返回文章列表/ }).click();
  await expect(page).toHaveURL(/\/reader\/$/);
  await expect(page.getByRole('heading', { name: '阅读文章' })).toBeVisible();
  expect(await hasNavigationMarker(page)).toBe(true);
});

test('drag selection expands to a sentence, parse is single-flight, reopens GC and L2 never writes canvas', async ({
  page,
}) => {
  const backend = new MockReadBackend();
  await openArticle(page, backend);

  await dragWithinSentence(page, 0, 0, 2, 13);
  const selectionPanel = page.locator('.selection-panel');
  await expect(selectionPanel.locator('.selection-preview')).toHaveText(
    'Alpha one jumps over.',
  );
  await expect(selectionPanel).toContainText('已自动扩展为整句');
  await expect(selectionPanel.locator('.selection-count')).toContainText('21 / 2000');

  backend.parseLayer = sentenceLayer();
  let releaseParse: () => void = () => undefined;
  backend.parseGate = new Promise<void>((resolve) => {
    releaseParse = resolve;
  });
  // The accessible name intentionally changes while the request is in flight.
  const parseButton = selectionPanel.getByRole('button', { name: /^拆分(语法|中…)$/ });
  await expect(parseButton).toBeEnabled();
  await parseButton.click();

  await expect(parseButton).toHaveText('拆分中…');
  await expect(parseButton).toBeDisabled();
  await expect(parseButton).toHaveAttribute('aria-busy', 'true');
  await expect.poll(() => backend.requestsFor('POST', '/grammar/parse').length).toBe(1);
  await expect(page.getByTestId('grammar-card')).toContainText('第一项翻译');
  expect(backend.requestsFor('PUT', '/canvas')).toHaveLength(0);

  releaseParse();
  await expect(page.getByTestId('grammar-card')).toContainText('整句新翻译');
  await expect(page.getByText('第一项翻译', { exact: true })).toHaveCount(0);
  await expect(parseButton).toHaveText('拆分语法');
  await expect(parseButton).toBeEnabled();
  await expect(parseButton).toHaveAttribute('aria-busy', 'false');
  await expect(page.getByTestId('l2-overlay').locator('[data-item-id="g1"]')).toHaveCount(0);
  expect(
    await page.locator('[data-testid="l2-overlay"] [data-item-id="g2"]').count(),
  ).toBeGreaterThan(0);

  const parseRequests = backend.requestsFor('POST', '/grammar/parse');
  expect(parseRequests).toHaveLength(1);
  expect(parseRequests[0].body).toEqual({
    text: 'Alpha one jumps over.',
    anchor: firstSentenceAnchor,
  });
  expect(backend.requestsFor('PUT', '/canvas')).toHaveLength(0);
  await expect(page.getByTestId('canvas-version')).toHaveText('画布版本 v3');

  const uploadsBeforeReload = parseRequests.length;
  await page.reload();
  await expect(page.getByTestId('grammar-card')).toContainText('整句新翻译');
  expect(backend.requestsFor('POST', '/grammar/parse')).toHaveLength(uploadsBeforeReload);
  expect(backend.requestsFor('PUT', '/canvas')).toHaveLength(0);

  await page.getByRole('button', { name: '选中此项', exact: true }).click();
  await expect(page.getByRole('button', { name: '已选中', exact: true })).toBeVisible();

  const subjectChip = page.getByRole('button', { name: '主语', exact: true });
  await subjectChip.click();
  await expect(subjectChip).toHaveAttribute('aria-pressed', 'true');
  await expect(
    page
      .locator('[data-testid="l2-overlay"] [data-item-id="g2"][data-tag="主语"]')
      .first(),
  ).toHaveAttribute('data-active', 'true');

  await page.getByRole('button', { name: /^删除语法项：/ }).click();

  await expect(page.getByTestId('grammar-card')).toHaveCount(0);
  await expect(page.getByRole('button', { name: '已选中', exact: true })).toHaveCount(0);
  await expect(page.getByTestId('l2-overlay').locator('[data-item-id]')).toHaveCount(0);
  expect(backend.requestsFor('DELETE', '/grammar/items/')).toHaveLength(1);
  expect(backend.requestsFor('DELETE', '/grammar/items/')[0].path).toBe(
    '/read/articles/a1/grammar/items/g2',
  );
  expect(backend.requestsFor('POST', '/grammar/parse')).toHaveLength(uploadsBeforeReload);
  expect(backend.requestsFor('PUT', '/canvas')).toHaveLength(0);
  await expect(page.getByTestId('canvas-version')).toHaveText('画布版本 v3');
});

test('a paragraph selection rebuilds exact text, keeps the old L2 after failure and retries without a canvas PUT', async ({
  page,
}) => {
  const backend = new MockReadBackend();
  await openArticle(page, backend);

  await selectByDom(page, {
    startPara: 0,
    startSentence: 0,
    startOffset: 1,
    endPara: 0,
    endSentence: 1,
    endOffset: 5,
  });
  const selectionPanel = page.locator('.selection-panel');
  await expect(selectionPanel.locator('.selection-preview')).toHaveText(
    'Alpha one jumps over.Beta two is here.',
  );
  await expect(selectionPanel).toContainText('已自动扩展为整段');

  backend.parseFailuresRemaining = 1;
  backend.parseLayer = paragraphLayer();
  await selectionPanel.getByRole('button', { name: '拆分语法' }).click();

  await expect(selectionPanel.getByRole('alert')).toContainText('AI 拆分暂不可用');
  const retryButton = selectionPanel.getByRole('button', { name: '重试拆分' });
  await expect(retryButton).toBeVisible();
  await expect(page.getByTestId('grammar-card')).toHaveCount(1);
  await expect(page.getByTestId('grammar-card')).toContainText('第一项翻译');
  expect(backend.requestsFor('POST', '/grammar/parse')).toHaveLength(1);
  expect(backend.requestsFor('PUT', '/canvas')).toHaveLength(0);

  await retryButton.click();
  await expect(page.getByTestId('grammar-card')).toContainText('重试成功翻译');
  await expect(selectionPanel.getByRole('button', { name: '重试拆分' })).toHaveCount(0);
  await expect(page.getByText('第一项翻译', { exact: true })).toHaveCount(0);
  expect(
    await page.locator('[data-testid="l2-overlay"] [data-item-id="g3"]').count(),
  ).toBeGreaterThan(0);

  const parseRequests = backend.requestsFor('POST', '/grammar/parse');
  expect(parseRequests).toHaveLength(2);
  for (const request of parseRequests) {
    expect(request.body).toEqual({
      text: 'Alpha one jumps over.Beta two is here.',
      anchor: firstParagraphAnchor,
    });
  }
  expect(backend.requestsFor('PUT', '/canvas')).toHaveLength(0);
  await expect(page.getByTestId('canvas-version')).toHaveText('画布版本 v3');
});

test('L1/L2 SVG geometry continues to match native Ranges after zoom, window resize and font reflow', async ({
  page,
}) => {
  const backend = new MockReadBackend();
  await openArticle(page, backend);

  await expect(page.getByTestId('l1-overlay')).toHaveCount(1);
  await expect(page.getByTestId('l2-overlay')).toHaveCount(1);
  expect(
    await page.evaluate(() => {
      const l1 = document.querySelector('[data-testid="l1-overlay"]');
      const l2 = document.querySelector('[data-testid="l2-overlay"]');
      const stage = document.querySelector('[data-testid="reader-stage"]');
      return (
        l1 !== null &&
        l2 !== null &&
        l1.parentElement === stage &&
        l2.parentElement === stage
      );
    }),
  ).toBe(true);

  // Create a real L1 highlight of the first sentence so both overlay layers
  // are measured against freshly computed Range boxes.
  await selectByDom(page, {
    startPara: 0,
    startSentence: 0,
    startOffset: 0,
    endPara: 0,
    endSentence: 0,
    endOffset: null,
  });
  await page.locator('.selection-panel .selection-preview').waitFor();
  await page.getByRole('button', { name: '高亮所选' }).click();
  await expect(
    page.locator('[data-testid="l1-overlay"] [data-annotation-id]').first(),
  ).toBeVisible();
  await expect(page.getByTestId('l2-overlay').locator('[data-item-id="g1"]').first()).toBeVisible();
  await expectOverlaysAligned(page);

  await page.getByRole('button', { name: '放大' }).click();
  await expect(page.getByTestId('view-scale')).toHaveText('125%');
  await expect(page.getByTestId('reader-stage')).toHaveAttribute('data-scale', '1.25');
  await expectOverlaysAligned(page);

  await page.setViewportSize({ width: 840, height: 1000 });
  await expect.poll(async () => (await measureOverlays(page)).scale).toBe('1.25');
  await expectOverlaysAligned(page);

  await page.addStyleTag({
    content: [
      '.article-body {',
      '  max-width: 200px;',
      '  font-family: Georgia, "Times New Roman", serif;',
      '  font-size: 27px;',
      '  line-height: 1.9;',
      '  letter-spacing: 0.03em;',
      '}',
    ].join('\n'),
  });
  await page.evaluate(async () => {
    await document.fonts.ready;
  });
  await expect.poll(async () => (await measureOverlays(page)).fontSize).toBe('27px');
  await expect
    .poll(async () => (await measureOverlays(page)).l1RectCount, { timeout: 8_000 })
    .toBeGreaterThan(1);
  await expectOverlaysAligned(page);
});

test('a canvas 409 keeps the local draft, then explicit overwrite uses the conflict version', async ({
  page,
}) => {
  const backend = new MockReadBackend();
  await openArticle(page, backend);

  await selectByDom(page, {
    startPara: 0,
    startSentence: 0,
    startOffset: 0,
    endPara: 0,
    endSentence: 0,
    endOffset: null,
  });
  backend.conflictNextPut = true;
  await page.getByRole('button', { name: '高亮所选' }).click();

  const conflict = page.getByTestId('canvas-conflict');
  await expect(conflict).toBeVisible();
  await expect(conflict).toContainText('服务端版本 v10');
  await expect(page.getByTestId('canvas-version')).toHaveText('画布版本 v3');
  await expect(page.getByTestId('save-status')).toHaveText('自动保存已暂停（版本冲突）');
  await expect(
    page.locator('[data-testid="l1-overlay"] [data-annotation-id]'),
  ).toHaveCount(1);
  await expect(page.locator('.annotation-list .annotation-item')).toHaveCount(1);
  expect(backend.requestsFor('PUT', '/canvas')).toHaveLength(1);

  await page.getByRole('button', { name: '明确以本地覆盖' }).click();
  await expect(page.getByTestId('canvas-version')).toHaveText('画布版本 v11');
  await expect(conflict).toHaveCount(0);
  await expect(page.getByTestId('save-status')).toHaveText('已保存');
  await expect(page.getByRole('button', { name: '撤销', exact: true })).toBeDisabled();
  await expect
    .poll(() => backend.requestsFor('PUT', '/canvas').length)
    .toBe(2);

  const puts = backend.requestsFor('PUT', '/canvas').map(
    (request) =>
      request.body as {
        base_version: number;
        annotations: { items: unknown[] };
      },
  );
  expect(puts[0].base_version).toBe(3);
  expect(puts[1].base_version).toBe(10);
  expect(puts[1].annotations.items).toHaveLength(1);
  expect(backend.canvas.canvas_version).toBe(11);
});
