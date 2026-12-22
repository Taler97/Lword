import { describe, expect, it } from 'vitest';
import { articleOnlyPath, articlePath, parseRoute } from './router';

describe('parseRoute — article-only view switch', () => {
  it('keeps the existing article route when the view query is absent or unknown', () => {
    expect(parseRoute('/reader/articles/a1')).toEqual({ name: 'article', articleUid: 'a1' });
    expect(parseRoute('/reader/articles/a1', '?view=canvas')).toEqual({
      name: 'article',
      articleUid: 'a1',
    });
  });

  it('recognizes only view=article, with or without a trailing slash', () => {
    expect(parseRoute('/reader/articles/a1', '?view=article')).toEqual({
      name: 'articleOnly',
      articleUid: 'a1',
    });
    expect(parseRoute('/reader/articles/a1/', '?foo=1&view=article')).toEqual({
      name: 'articleOnly',
      articleUid: 'a1',
    });
  });

  it('builds an article-only URL that round-trips encoded ids', () => {
    const path = articleOnlyPath('a b/测试');
    expect(path).toBe('/reader/articles/a%20b%2F%E6%B5%8B%E8%AF%95?view=article');
    expect(parseRoute(path.split('?')[0], '?view=article')).toEqual({
      name: 'articleOnly',
      articleUid: 'a b/测试',
    });
    expect(articlePath('a1')).toBe('/reader/articles/a1');
  });

  it('treats a malformed uri component as not found instead of throwing', () => {
    expect(parseRoute('/reader/articles/%E0%A4%A')).toEqual({ name: 'notFound' });
  });
});
