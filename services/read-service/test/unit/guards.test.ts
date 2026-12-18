import Fastify, { type FastifyInstance } from 'fastify';
import { describe, expect, it } from 'vitest';
import { AppError, Codes, toErrorResponse } from '../../src/http/errors.js';
import { registerGuards } from '../../src/http/guards.js';

type Deferred = { promise: Promise<void>; resolve: () => void };

function deferred(): Deferred {
  let resolve!: () => void;
  const promise = new Promise<void>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

const OVERLOADED = { code: Codes.UNAVAILABLE, message: 'service overloaded', data: null };

type Harness = {
  app: FastifyInstance;
  waitForHold: () => Promise<void>;
  releaseHold: () => void;
};

/** 一个可手动卡住的 /hold 路由，用来精确控制“在途请求”。 */
async function buildHarness(concurrencyMax: number): Promise<Harness> {
  const app = Fastify({ logger: false });
  registerGuards(app, { rateLimitRps: 0, concurrencyMax });
  app.setErrorHandler((error, request, reply) => {
    const { status, body } = toErrorResponse(error, request.id);
    reply.status(status).send(body);
  });

  let gate = deferred();
  const entered: Array<() => void> = [];
  app.get('/hold', async () => {
    entered.shift()?.();
    await gate.promise;
    return { ok: true };
  });
  app.get('/ping', async () => ({ ok: true }));
  app.get('/bad', async () => {
    throw new AppError(400, Codes.INVALID_PARAM, 'bad request');
  });
  await app.ready();

  return {
    app,
    waitForHold: () =>
      new Promise<void>((resolve) => {
        entered.push(resolve);
      }),
    releaseHold: () => {
      gate.resolve();
      gate = deferred();
    },
  };
}

/** 轮询直到拿到期望状态；用来等 raw 'close' 这类异步信号。 */
async function fetchUntilStatus(url: string, expected: number, timeoutMs = 1000): Promise<Response> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const response = await fetch(url);
    await response.arrayBuffer();
    if (response.status === expected) {
      return response;
    }
    if (Date.now() > deadline) {
      throw new Error(`timed out waiting for HTTP ${expected}, last was ${response.status}`);
    }
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
}

describe('registerGuards 并发上限（#10）', () => {
  it('max=1：在途占满时拒绝新请求，完成后额度归还', async () => {
    const harness = await buildHarness(1);
    try {
      const entered = harness.waitForHold();
      const held = harness.app.inject({ method: 'GET', url: '/hold' });
      await entered;

      const rejected = await harness.app.inject({ method: 'GET', url: '/ping' });
      expect(rejected.statusCode).toBe(503);
      expect(rejected.json()).toEqual(OVERLOADED);

      // 被拒的请求不得释放名额：A 仍挂起，再来一个也必须被拒。
      const stillRejected = await harness.app.inject({ method: 'GET', url: '/ping' });
      expect(stillRejected.statusCode).toBe(503);

      harness.releaseHold();
      const heldResponse = await held;
      expect(heldResponse.statusCode).toBe(200);

      const next = await harness.app.inject({ method: 'GET', url: '/ping' });
      expect(next.statusCode).toBe(200);
    } finally {
      harness.releaseHold();
      await harness.app.close();
    }
  });

  it('被准入但以 400 失败的请求同样归还额度', async () => {
    const harness = await buildHarness(1);
    try {
      const bad = await harness.app.inject({ method: 'GET', url: '/bad' });
      expect(bad.statusCode).toBe(400);

      const ping = await harness.app.inject({ method: 'GET', url: '/ping' });
      expect(ping.statusCode).toBe(200);
    } finally {
      await harness.app.close();
    }
  });

  it.each([0, -1])('concurrencyMax=%i 保持“关闭”语义，可同时挂起多个请求', async (max) => {
    const harness = await buildHarness(max);
    try {
      const entered = [harness.waitForHold(), harness.waitForHold()];
      const a = harness.app.inject({ method: 'GET', url: '/hold' });
      const b = harness.app.inject({ method: 'GET', url: '/hold' });
      await Promise.all(entered);

      const ping = await harness.app.inject({ method: 'GET', url: '/ping' });
      expect(ping.statusCode).toBe(200);

      harness.releaseHold();
      const [ra, rb] = await Promise.all([a, b]);
      expect(ra.statusCode).toBe(200);
      expect(rb.statusCode).toBe(200);
    } finally {
      harness.releaseHold();
      await harness.app.close();
    }
  });

  it('客户端提前断开：raw close 释放额度，不依赖 handler 完成', async () => {
    const harness = await buildHarness(1);
    const baseUrl = await harness.app.listen({ port: 0, host: '127.0.0.1' });
    try {
      const entered = harness.waitForHold();
      const controller = new AbortController();
      const aborted = fetch(`${baseUrl}/hold`, { signal: controller.signal });
      await entered;

      const whileHeld = await fetch(`${baseUrl}/ping`);
      expect(whileHeld.status).toBe(503);
      await whileHeld.arrayBuffer();

      controller.abort();
      await expect(aborted).rejects.toThrow();

      // /hold 的 handler 还卡在 gate 上：此时能拿到 200 只可能是 raw 'close' 归还了名额。
      const afterAbort = await fetchUntilStatus(`${baseUrl}/ping`, 200);
      expect(afterAbort.status).toBe(200);

      const next = await fetch(`${baseUrl}/ping`);
      expect(next.status).toBe(200);
      await next.arrayBuffer();
    } finally {
      harness.releaseHold();
      await harness.app.close();
    }
  });

  it('正常完成后 onResponse 与 raw close 都触发时不会多减，计数不为负', async () => {
    const harness = await buildHarness(1);
    const baseUrl = await harness.app.listen({ port: 0, host: '127.0.0.1' });
    try {
      const first = await fetch(`${baseUrl}/ping`);
      expect(first.status).toBe(200);
      await first.arrayBuffer();
      // 等 finish→onResponse 与 close 两路信号都结算完。
      await new Promise((resolve) => setTimeout(resolve, 30));

      const entered = harness.waitForHold();
      const held = fetch(`${baseUrl}/hold`);
      await entered;

      // 若上个请求被释放两次（计数变成 -1），这里会错误地放行。
      const whileHeld = await fetch(`${baseUrl}/ping`);
      expect(whileHeld.status).toBe(503);
      await whileHeld.arrayBuffer();

      harness.releaseHold();
      const heldResponse = await held;
      expect(heldResponse.status).toBe(200);
      await heldResponse.arrayBuffer();

      const after = await fetchUntilStatus(`${baseUrl}/ping`, 200);
      expect(after.status).toBe(200);
    } finally {
      harness.releaseHold();
      await harness.app.close();
    }
  });
});
