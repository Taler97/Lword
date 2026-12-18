import Fastify, { type FastifyInstance, type FastifyReply } from 'fastify';
import { describe, expect, it } from 'vitest';
import { toErrorResponse } from '../../src/http/errors.js';
import { registerGuards } from '../../src/http/guards.js';

type Waiter = () => void;

function deferred(): { promise: Promise<void>; resolve: () => void } {
  let resolve!: () => void;
  const promise = new Promise<void>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

async function waitForCount(
  count: () => number,
  waiters: Waiter[],
  target: number,
): Promise<void> {
  while (count() < target) {
    await new Promise<void>((resolve) => {
      waiters.push(resolve);
    });
  }
}

function notify(waiters: Waiter[]): void {
  for (const resolve of waiters.splice(0)) {
    resolve();
  }
}

type Harness = {
  app: FastifyInstance;
  url: string;
  waitForEntries: (count: number) => Promise<void>;
  waitForHoldResponses: (count: number) => Promise<void>;
  waitForClosed: (count: number) => Promise<void>;
  release: () => void;
  close: () => Promise<void>;
};

async function startHarness(concurrencyMax: number): Promise<Harness> {
  const app = Fastify({ logger: false, forceCloseConnections: true });
  app.setErrorHandler((error, request, reply) => {
    const { status, body } = toErrorResponse(error, request.id);
    reply.status(status).send(body);
  });
  registerGuards(app, { rateLimitRps: 0, concurrencyMax });

  const gate = deferred();
  let entered = 0;
  let holdResponses = 0;
  let closed = 0;
  const enteredWaiters: Waiter[] = [];
  const holdResponseWaiters: Waiter[] = [];
  const closedWaiters: Waiter[] = [];

  const trackClose = (reply: FastifyReply): void => {
    reply.raw.once('close', () => {
      closed += 1;
      notify(closedWaiters);
    });
  };

  app.get('/hold', async (_request, reply) => {
    entered += 1;
    notify(enteredWaiters);
    trackClose(reply);
    await gate.promise;
    return { ok: true };
  });
  app.get('/fast', async (_request, reply) => {
    trackClose(reply);
    return { ok: true };
  });

  // 在护栏的 onResponse 之后注册，确认释放动作已经执行。
  app.addHook('onResponse', async (request) => {
    if (request.url === '/hold') {
      holdResponses += 1;
      notify(holdResponseWaiters);
    }
  });

  const url = await app.listen({ port: 0, host: '127.0.0.1' });

  return {
    app,
    url,
    waitForEntries: (count) => waitForCount(() => entered, enteredWaiters, count),
    waitForHoldResponses: (count) => waitForCount(() => holdResponses, holdResponseWaiters, count),
    waitForClosed: (count) => waitForCount(() => closed, closedWaiters, count),
    release: () => gate.resolve(),
    close: async () => {
      gate.resolve();
      await app.close();
    },
  };
}

describe('并发护栏', () => {
  it('max=1：A 占用时拒绝 B / C，A 完成后下一个请求成功', async () => {
    const harness = await startHarness(1);
    try {
      const a = fetch(`${harness.url}/hold`);
      await harness.waitForEntries(1);

      const b = await fetch(`${harness.url}/fast`);
      expect(b.status).toBe(503);
      expect(await b.json()).toEqual({ code: 90002, message: 'service overloaded', data: null });

      const c = await fetch(`${harness.url}/fast`);
      expect(c.status).toBe(503);
      await c.json();

      harness.release();
      const aResponse = await a;
      expect(aResponse.status).toBe(200);
      await aResponse.json();
      await harness.waitForHoldResponses(1);

      const next = await fetch(`${harness.url}/fast`);
      expect(next.status).toBe(200);
      await next.json();
    } finally {
      await harness.close();
    }
  });

  it('max=1：客户端中止 A 后名额归还，下一个请求成功', async () => {
    const harness = await startHarness(1);
    try {
      const controller = new AbortController();
      const aborted = fetch(`${harness.url}/hold`, { signal: controller.signal }).catch(
        (error: unknown) => error,
      );
      await harness.waitForEntries(1);

      controller.abort();
      const error = await aborted;
      expect(error).toBeInstanceOf(Error);
      await harness.waitForClosed(1);

      const next = await fetch(`${harness.url}/fast`);
      expect(next.status).toBe(200);
      await next.json();
      await harness.waitForClosed(2);

      harness.release();
    } finally {
      await harness.close();
    }
  });

  it('max=1：已完成请求的两次释放路径不会让计数变负', async () => {
    const harness = await startHarness(1);
    try {
      const first = await fetch(`${harness.url}/fast`);
      expect(first.status).toBe(200);
      await first.json();
      // 等 onResponse 与 raw close 都跑过：若重复扣减，计数会变 -1。
      await harness.waitForClosed(1);

      const a = fetch(`${harness.url}/hold`);
      await harness.waitForEntries(1);
      const b = await fetch(`${harness.url}/fast`);
      expect(b.status).toBe(503);
      await b.json();

      harness.release();
      const aResponse = await a;
      expect(aResponse.status).toBe(200);
      await aResponse.json();
      await harness.waitForHoldResponses(1);

      const next = await fetch(`${harness.url}/fast`);
      expect(next.status).toBe(200);
      await next.json();
    } finally {
      await harness.close();
    }
  });

  it('concurrencyMax <= 0 仍关闭并发护栏', async () => {
    const harness = await startHarness(0);
    try {
      const a = fetch(`${harness.url}/hold`);
      const b = fetch(`${harness.url}/hold`);
      await harness.waitForEntries(2);
      harness.release();

      const responses = await Promise.all([a, b]);
      expect(responses.map((response) => response.status)).toEqual([200, 200]);
      await Promise.all(responses.map((response) => response.json()));
    } finally {
      await harness.close();
    }
  });
});
