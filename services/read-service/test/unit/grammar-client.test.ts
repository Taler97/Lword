import { createServer, type Server } from 'node:http';
import { afterEach, describe, expect, it } from 'vitest';
import { HttpGrammarGenerator } from '../../src/clients/grammar.js';
import { GRAMMAR_PARSER, type GrammarMessage } from '../../src/domain/grammar-version.js';
import { testConfig } from '../contract/fakes.js';

let server: Server | null = null;

const MESSAGES: GrammarMessage[] = [
  { role: 'system', content: '只输出 JSON。' },
  { role: 'user', content: 'The dog runs.' },
];

afterEach(async () => {
  if (server) {
    await new Promise<void>((resolve) => server!.close(() => resolve()));
    server = null;
  }
});

async function listen(
  handler: (request: { body: Record<string, unknown>; headers: Record<string, string | string[] | undefined> }) => {
    status: number;
    body: unknown;
  },
): Promise<string> {
  let captured: { body: Record<string, unknown>; headers: Record<string, string | string[] | undefined> } | null = null;
  server = createServer((request, response) => {
    let raw = '';
    request.setEncoding('utf8');
    request.on('data', (chunk: string) => {
      raw += chunk;
    });
    request.on('end', () => {
      captured = { body: JSON.parse(raw) as Record<string, unknown>, headers: request.headers };
      const result = handler(captured);
      response.writeHead(result.status, { 'content-type': 'application/json' });
      response.end(JSON.stringify(result.body));
    });
  });
  await new Promise<void>((resolve) => server!.listen(0, '127.0.0.1', resolve));
  const address = server.address();
  if (!address || typeof address === 'string') {
    throw new Error('test server has no port');
  }
  (server as Server & { captured?: typeof captured }).captured = captured;
  (server as Server & { lastRequest?: () => typeof captured }).lastRequest = () => captured;
  return `http://127.0.0.1:${address.port}`;
}

describe('HttpGrammarGenerator (Qwen JSON mode)', () => {
  it('请求带 enable_thinking:false、response_format:json_object、固定模型和原样消息，并返回 content 原文', async () => {
    const content = JSON.stringify({ translation_zh: '狗跑得快。', structure: { trunk: [{ start: 0, end: 17 }], predicates: [{ start: 8, end: 12 }], modifiers: [] } });
    const baseUrl = await listen(() => ({
      status: 200,
      body: {
        choices: [
          {
            message: {
              content,
            },
          },
        ],
      },
    }));
    const generator = new HttpGrammarGenerator({
      ...testConfig,
      grammarLlmBaseUrl: baseUrl,
      grammarLlmApiKey: 'test-key',
    });
    const controller = new AbortController();
    const result = await generator.generate(MESSAGES, { signal: controller.signal });
    expect(result).toBe(content);

    const captured = (server as Server & {
      lastRequest?: () => { body: Record<string, unknown>; headers: Record<string, string | string[] | undefined> } | null;
    }).lastRequest?.();
    expect(captured).toBeTruthy();
    expect(captured!.body).toMatchObject({
      model: GRAMMAR_PARSER.modelId,
      response_format: { type: 'json_object' },
      temperature: 0,
      enable_thinking: false,
      messages: MESSAGES,
    });
    expect(captured!.headers.authorization).toBe('Bearer test-key');
  });

  it('缺 API key 不发起请求；上游非 2xx 抛错且错误不含密钥', async () => {
    const missing = new HttpGrammarGenerator({ ...testConfig, grammarLlmBaseUrl: 'http://127.0.0.1:1', grammarLlmApiKey: null });
    await expect(missing.generate(MESSAGES, { signal: new AbortController().signal })).rejects.toThrow('GRAMMAR_LLM_API_KEY');

    const baseUrl = await listen(() => ({ status: 500, body: { error: 'secret upstream body' } }));
    const generator = new HttpGrammarGenerator({
      ...testConfig,
      grammarLlmBaseUrl: baseUrl,
      grammarLlmApiKey: 'test-key',
    });
    await expect(generator.generate(MESSAGES, { signal: new AbortController().signal })).rejects.toThrow('HTTP 500');
    await expect(
      generator.generate(MESSAGES, { signal: new AbortController().signal }),
    ).rejects.not.toThrow('test-key');
  });
});