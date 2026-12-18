import type { FastifyInstance } from 'fastify';
import { rateLimited, unavailable } from './errors.js';

export type GuardOptions = {
  rateLimitRps: number;
  concurrencyMax: number;
};

/**
 * 进程内限流 + 在途请求上限（设计稿 §2.8）。
 * P0 只做单实例内存计数：多副本部署时各自计数，真实 QPS 靠日志汇总。
 */
export function registerGuards(app: FastifyInstance, options: GuardOptions): void {
  if (options.rateLimitRps > 0) {
    const buckets = new Map<string, { windowStart: number; count: number }>();
    app.addHook('onRequest', async (request) => {
      const now = Date.now();
      const key = request.ip;
      const bucket = buckets.get(key);
      if (!bucket || now - bucket.windowStart >= 1000) {
        buckets.set(key, { windowStart: now, count: 1 });
        return;
      }
      bucket.count += 1;
      if (bucket.count > options.rateLimitRps) {
        throw rateLimited();
      }
    });
  }

  if (options.concurrencyMax > 0) {
    let inflight = 0;
    const releases = new WeakMap<object, () => void>();

    app.addHook('onRequest', async (request, reply) => {
      if (inflight >= options.concurrencyMax) {
        throw unavailable('service overloaded');
      }
      inflight += 1;

      let released = false;
      const release = (): void => {
        if (released) {
          return;
        }
        released = true;
        inflight -= 1;
      };
      // 只有已准入的请求登记释放函数；拒绝的请求从不占用名额。
      releases.set(request, release);
      // 客户端中途断开时 onResponse 不一定会执行，close 兜底释放。
      reply.raw.once('close', release);
    });
    app.addHook('onResponse', async (request) => {
      releases.get(request)?.();
    });
  }
}
