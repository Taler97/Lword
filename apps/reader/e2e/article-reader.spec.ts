import { expect, test, type Page } from '@playwright/test';
import { testArticle } from '../src/test/fixtures';
import { E2E_EMAIL, E2E_TOKEN, MockReadBackend } from './mockBackend';

async function seedSession(page: Page): Promise<void> {
  await page.addInitScript(
    ({ tokenKey, userKey, token, email }: Record<string, string>) => {
      window.sessionStorage.setItem(tokenKey, token);
      window.sessionStorage.setItem(
        userKey,
        JSON.stringify({ user_id: 'e2e-reader', email, nickname: 'E2E Reader' }),
      );
    },
    {
      tokenKey: 'retain_reader.access_token',
      userKey: 'retain_reader.user',
      token: E2E_TOKEN,
      email: E2E_EMAIL,
    },
  );
}

test('article-only view: one article GET, no reader chrome, and no horizontal overflow at seven widths', async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  await seedSession(page);
  const backend = new MockReadBackend();
  await backend.install(page);

  await page.goto(`/reader/articles/${testArticle.article_uid}?view=article`);
  await expect(page.getByRole('heading', { level: 1, name: testArticle.title })).toBeVisible();
  await expect(page.locator('.article-reader-view')).toBeVisible();

  expect(backend.requests).toHaveLength(1);
  expect(backend.requests[0]).toMatchObject({
    method: 'GET',
    path: `/read/articles/${testArticle.article_uid}`,
    authorization: `Bearer ${E2E_TOKEN}`,
  });
  await expect(page.locator('.app-header')).toHaveCount(0);
  await expect(page.locator('[data-para]')).toHaveCount(2);
  await expect(page.locator('[data-sentence]')).toHaveCount(3);
  await expect(page.getByRole('link', { name: /完整阅读器/ })).toHaveAttribute(
    'href',
    `/reader/articles/${testArticle.article_uid}`,
  );
  await expect(page.getByRole('progressbar', { name: '全文阅读进度' })).toHaveAttribute(
    'aria-valuenow',
    '0',
  );

  const desktop = await page.evaluate(() => {
    const head = document.querySelector('.article-reader-article h1');
    const body = document.querySelector('.article-reader-body__text p');
    const content = document.querySelector('.article-reader-content');
    const topbar = document.querySelector('.article-reader-topbar');
    const byline = document.querySelector('.article-reader-byline');
    if (!head || !body || !content || !topbar) throw new Error('Missing article layout');
    return {
      contentWidth: content.getBoundingClientRect().width,
      contentLeft: content.getBoundingClientRect().left,
      topbarHeight: topbar.getBoundingClientRect().height,
      titleFont: getComputedStyle(head).fontSize,
      bodyFont: getComputedStyle(body).fontSize,
      bodyLineHeight: getComputedStyle(body).lineHeight,
      bodyFontFamily: getComputedStyle(body).fontFamily,
      bylineText: byline?.textContent ?? null,
    };
  });
  expect(desktop.contentWidth).toBeCloseTo(752, 0);
  expect(desktop.contentLeft).toBeCloseTo((1440 - 752) / 2, 0);
  expect(desktop.topbarHeight).toBe(64);
  expect(desktop.titleFont).toBe('64px');
  expect(desktop.bodyFont).toBe('20.5px');
  expect(desktop.bodyFontFamily).toContain('Iowan Old Style');
  expect(Number.parseFloat(desktop.bodyLineHeight)).toBeGreaterThan(30);
  expect(desktop.bylineText).toBe('Reader Test');

  for (const width of [1180, 1024, 768, 430, 390, 360, 320]) {
    await page.setViewportSize({ width, height: 900 });
    await expect
      .poll(
        () =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= document.documentElement.clientWidth,
          ),
        { message: `Horizontal overflow at ${width}px` },
      )
      .toBe(true);
  }

  await page.setViewportSize({ width: 390, height: 844 });
  const phone = await page.evaluate(() => {
    const content = document.querySelector('.article-reader-content');
    const topbar = document.querySelector('.article-reader-topbar');
    const switchLink = document.querySelector('.article-reader-topbar__link--switch');
    if (!content || !topbar || !switchLink) throw new Error('Missing phone layout');
    return {
      contentWidth: content.getBoundingClientRect().width,
      viewportWidth: window.innerWidth,
      scrollWidth: document.documentElement.scrollWidth,
      topbarLinkHeight: switchLink.getBoundingClientRect().height,
    };
  });
  expect(phone.contentWidth).toBeCloseTo(358, 0);
  expect(phone.scrollWidth).toBeLessThanOrEqual(phone.viewportWidth);
  expect(phone.topbarLinkHeight).toBeGreaterThanOrEqual(44);

  const bodyBox = await page.getByRole('heading', { level: 1 }).boundingBox();
  expect(bodyBox).not.toBeNull();
  expect(bodyBox!.width).toBeLessThanOrEqual(358);
});

test('full reader links into article-only view; switching back restores the full reader', async ({
  page,
}) => {
  await seedSession(page);
  const backend = new MockReadBackend();
  await backend.install(page);

  await page.goto(`/reader/articles/${testArticle.article_uid}`);
  await expect(page.getByRole('heading', { level: 1, name: testArticle.title })).toBeVisible();
  await expect(page.getByTestId('grammar-card')).toContainText('第一项翻译');
  const fullReaderRequests = backend.requests.length;
  expect(fullReaderRequests).toBeGreaterThan(0);

  await page.getByRole('link', { name: /纯文章视图/ }).click();
  await expect(page).toHaveURL(
    `/reader/articles/${testArticle.article_uid}?view=article`,
  );
  await expect(page.locator('.article-reader-view')).toBeVisible();
  await expect(page.locator('.app-header')).toHaveCount(0);
  await expect
    .poll(
      () => backend.requests.slice(fullReaderRequests).filter((request) => request.method === 'GET'),
    )
    .toHaveLength(1);
  expect(backend.requests.slice(fullReaderRequests)[0].path).toBe(
    `/read/articles/${testArticle.article_uid}`,
  );

  await page.getByRole('link', { name: /完整阅读器/ }).click();
  await expect(page).toHaveURL(`/reader/articles/${testArticle.article_uid}`);
  await expect(page.locator('.reader-workspace')).toBeVisible();
  await expect(page.getByTestId('grammar-card')).toContainText('第一项翻译');
});
