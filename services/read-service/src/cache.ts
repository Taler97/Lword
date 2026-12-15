/**
 * 进程内 LRU，容量与 TTL 双限（设计稿 §2.15）。
 * 只缓存「算出来的视图」（states、生词率），不缓存可变的写路径。
 */
export class TtlLruCache<V> {
  private readonly items = new Map<string, { value: V; expiresAt: number }>();

  constructor(
    private readonly max: number,
    private readonly ttlMs: number,
    private readonly now: () => number = Date.now,
  ) {}

  get(key: string): V | undefined {
    const entry = this.items.get(key);
    if (!entry) {
      return undefined;
    }
    if (entry.expiresAt <= this.now()) {
      this.items.delete(key);
      return undefined;
    }
    // 命中后移到队尾：Map 迭代顺序即 LRU 顺序。
    this.items.delete(key);
    this.items.set(key, entry);
    return entry.value;
  }

  set(key: string, value: V): void {
    this.items.delete(key);
    this.items.set(key, { value, expiresAt: this.now() + this.ttlMs });
    while (this.items.size > this.max) {
      const oldest = this.items.keys().next();
      if (oldest.done) {
        break;
      }
      this.items.delete(oldest.value);
    }
  }

  get size(): number {
    return this.items.size;
  }
}
