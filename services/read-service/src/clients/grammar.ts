import type { Config } from '../config.js';
import { GRAMMAR_PARSER, GRAMMAR_SYSTEM_PROMPT } from '../domain/grammar-version.js';

export interface GrammarGenerator {
  /** 只发本次 text + 静态 system prompt；最多一次调用，不自动重试。 */
  generate(text: string, options: { signal: AbortSignal }): Promise<unknown>;
}

type GrammarConfig = Pick<Config, 'grammarLlmBaseUrl' | 'grammarLlmApiKey' | 'grammarLlmTimeoutMs'>;

type ChatCompletionResponse = {
  choices?: Array<{ message?: { content?: unknown } }>;
};

/**
 * DeepSeek OpenAI-compatible Chat Completions 适配器（Node 22 内置 fetch，不引 SDK）。
 * 强制 JSON 模式：每次请求都带 response_format: {type: "json_object"}。
 */
export class HttpGrammarGenerator implements GrammarGenerator {
  constructor(private readonly config: GrammarConfig) {}

  async generate(text: string, options: { signal: AbortSignal }): Promise<unknown> {
    if (!this.config.grammarLlmApiKey) {
      throw new Error('GRAMMAR_LLM_API_KEY is not configured');
    }
    const baseUrl = this.config.grammarLlmBaseUrl.replace(/\/+$/, '');
    const timeoutSignal = AbortSignal.timeout(this.config.grammarLlmTimeoutMs);
    const signal = AbortSignal.any([options.signal, timeoutSignal]);

    const response = await fetch(`${baseUrl}/chat/completions`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${this.config.grammarLlmApiKey}`,
      },
      body: JSON.stringify({
        model: GRAMMAR_PARSER.modelId,
        messages: [
          { role: 'system', content: GRAMMAR_SYSTEM_PROMPT },
          { role: 'user', content: text },
        ],
        temperature: 0,
        response_format: { type: 'json_object' },
      }),
      signal,
    });

    if (!response.ok) {
      // 不把上游响应正文或密钥写进日志 / 返回消息。
      throw new Error(`grammar LLM returned HTTP ${response.status}`);
    }

    const payload = (await response.json()) as ChatCompletionResponse;
    const content = payload.choices?.[0]?.message?.content;
    if (typeof content !== 'string' || content.trim().length === 0) {
      throw new Error('grammar LLM returned no message content');
    }
    return JSON.parse(content) as unknown;
  }
}
