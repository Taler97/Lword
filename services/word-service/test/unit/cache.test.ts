import { describe, expect, it } from 'vitest';
import { TtlLruCache } from '../../src/cache.js';

function clock(start = 1_000) {
  let now = start;
  return {
    now: () => now,
    advance(ms: number) {
      now += ms;
    },
  };
}

describe('TtlLruCache', () => {
  it('命中返回原值，未命中返回 undefined', () => {
    const cache = new TtlLruCache<number>(2, 1_000);
    cache.set('a', 1);
    expect(cache.get('a')).toBe(1);
    expect(cache.get('missing')).toBeUndefined();
    expect(cache.size).toBe(1);
  });

  it('超过 TTL 视为未命中并移除', () => {
    const time = clock();
    const cache = new TtlLruCache<number>(4, 1_000, time.now);
    cache.set('a', 1);
    time.advance(999);
    expect(cache.get('a')).toBe(1);
    time.advance(2);
    expect(cache.get('a')).toBeUndefined();
    expect(cache.size).toBe(0);
  });

  it('超过容量时淘汰最久未使用的一项', () => {
    const cache = new TtlLruCache<number>(2, 60_000);
    cache.set('a', 1);
    cache.set('b', 2);
    cache.get('a');
    cache.set('c', 3);
    expect(cache.get('b')).toBeUndefined();
    expect(cache.get('a')).toBe(1);
    expect(cache.get('c')).toBe(3);
    expect(cache.size).toBe(2);
  });

  it('重复写入同一 key 不占用新容量', () => {
    const cache = new TtlLruCache<number>(1, 60_000);
    cache.set('a', 1);
    cache.set('a', 2);
    expect(cache.size).toBe(1);
    expect(cache.get('a')).toBe(2);
  });

  it('容量或 TTL 非正时退化为不缓存', () => {
    const disabled = new TtlLruCache<number>(0, 60_000);
    disabled.set('a', 1);
    expect(disabled.get('a')).toBeUndefined();
    expect(disabled.size).toBe(0);
  });

  it('clear 清空全部条目', () => {
    const cache = new TtlLruCache<number>(4, 60_000);
    cache.set('a', 1);
    cache.set('b', 2);
    cache.clear();
    expect(cache.size).toBe(0);
    expect(cache.get('a')).toBeUndefined();
  });
});
