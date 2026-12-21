import type { Config } from '../config.js';
import { GRAMMAR_PARSER, type GrammarMessage } from '../domain/grammar-version.js';

export interface GrammarGenerator {
  /** 发送完整消息数组并返回原始 message.content；是否/如何重试由 service 决定。 */
  generate(messages: GrammarMessage[], options: { signal: AbortSignal }): Promise<string>;
}

type GrammarConfig = Pick<Config, 'grammarLlmBaseUrl' | 'grammarLlmApiKey' | 'grammarLlmTimeoutMs'>;

type ChatCompletionResponse = {
  choices?: Array<{ message?: { content?: unknown } }>;
};

/**
 * 千问 OpenAI-compatible Chat Completions 适配器（Node 22 内置 fetch，不引 SDK）。
 * 强制 JSON 模式并关闭 thinking；只返回 content 原文，校验由 service 负责。
 */
export class HttpGrammarGenerator implements GrammarGenerator {
  constructor(private readonly config: GrammarConfig) {}

  async generate(messages: GrammarMessage[], options: { signal: AbortSignal }): Promise<string> {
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
        messages,
        enable_thinking: false,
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
    return content;
  }
}
