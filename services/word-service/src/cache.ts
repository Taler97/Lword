/**
 * 进程内 LRU，容量与 TTL 双限（设计稿 §2.8）。
 * 没有写路径，因此不提供失效接口：靠 TTL 与部署重启过期。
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
    // 命中即刷新 LRU 位置
    this.items.delete(key);
    this.items.set(key, entry);
    return entry.value;
  }

  set(key: string, value: V): void {
    if (this.max <= 0 || this.ttlMs <= 0) {
      return;
    }
    this.items.delete(key);
    this.items.set(key, { value, expiresAt: this.now() + this.ttlMs });
    while (this.items.size > this.max) {
      const oldest = this.items.keys().next();
      if (oldest.done === true) {
        break;
      }
      this.items.delete(oldest.value);
    }
  }

  get size(): number {
    return this.items.size;
  }

  clear(): void {
    this.items.clear();
  }
}
