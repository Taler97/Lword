import type { FastifyInstance, FastifyRequest } from 'fastify';
import { rateLimited, unavailable } from './errors.js';

export type GuardOptions = {
  rateLimitRps: number;
  concurrencyMax: number;
};

/**
 * 进程内限流 + 在途请求上限（设计稿 §2.15）。
 * P0 只做单实例内存计数：多副本各自计数，真实 QPS 靠日志汇总。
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
    // 只有通过准入的请求才登记释放函数；onResponse 与 raw close 都调用它，
    // 一次性标志保证每个请求只归还一次额度（设计稿 #10）。
    const releases = new WeakMap<FastifyRequest, () => void>();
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
        releases.delete(request);
        reply.raw.off('close', release);
        inflight -= 1;
      };
      releases.set(request, release);
      // 客户端提前断开时不会有 onResponse，靠 raw close 归还额度。
      reply.raw.once('close', release);
    });
    app.addHook('onResponse', async (request) => {
      releases.get(request)?.();
    });
  }
}
