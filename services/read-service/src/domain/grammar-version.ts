/**
 * 词表 + 输出结构 + system prompt + 模型 ID 的唯一版本入口。
 * 任一改变必须提升 parserVersion；不能只通过环境变量换模型。
 */
import { GRAMMAR_TAGS, scanGrammarWordTokens, grammarBoundaryOffsets } from './grammar.js';

export const GRAMMAR_PARSER = {
  parserVersion: 'grammar-v2',
  promptVersion: 'prompt-v2',
  schemaVersion: 'schema-v1',
  modelId: 'qwen3.8-flash',
} as const;

export type GrammarMessage = {
  role: 'system' | 'user' | 'assistant';
  content: string;
};

export const GRAMMAR_SYSTEM_PROMPT = [
  '你是一个严谨的英语语法分析助手。',
  '输入是一段从文章中选出的英文。只翻译和分析这一段，不补充原文没有的信息。',
  '只输出一个 JSON 对象，不要输出 Markdown、代码围栏、注释或任何额外文字。',
  'JSON 必须恰好包含 translation_zh 和 labels：',
  '{"translation_zh":"完整中文翻译","labels":[{"tag":"主语","start":0,"end":4}]}',
  'translation_zh 是完整中文翻译，不能为空。',
  'labels 是语法成分列表，tag 只能取以下值之一：',
  '主语、谓语、宾语、定语、状语、补语、表语、系动词、主语从句、宾语从句、表语从句、同位语从句、定语从句、状语从句。',
  '不要使用「从句」「短语」等词表之外的泛化名称。',
  'start 和 end 是相对于所选英文的 UTF-16 偏移量，左闭右开，0 <= start < end <= 文本长度。',
  '每个区间必须覆盖有意义的非空白文本，边界不能切开英文单词（可以在连字符或标点处断开）。',
  '同一个区间只能给一个标签。两个区间只能互不相交或一个完整包含另一个，不能交叉。',
  'labels 最多 200 条；没有合适的标签时返回空数组。',
  '为避免下标错误，用户消息会附带原文和词元的 UTF-16 下标表。',
  '所有 label 的 start 和 end 只能从给出的边界整数中选取；不要自己重新数下标。',
  `tag 也只能使用系统消息中列出的 ${GRAMMAR_TAGS.length} 个标签：${GRAMMAR_TAGS.join('、')}。`,
  '不得使用「直接宾语」「间接宾语」等表外名称。',
].join('\n');

/** 首次请求：静态 system prompt + 只用本次 text 确定性派生的边界提示。 */
export function buildGrammarMessages(text: string): GrammarMessage[] {
  const tokens = scanGrammarWordTokens(text);
  const boundaries = grammarBoundaryOffsets(tokens);
  const tokenLines = tokens.map((token) => `${token.start}-${token.end} ${token.text}`);
  const userContent = [
    `原文（长度 ${text.length}）：`,
    text,
    '',
    '词元下标（start-end 词）：',
    ...tokenLines,
    '',
    `可用边界整数：${boundaries.join(', ')}`,
    '只返回规定的 JSON 对象。',
  ].join('\n');
  return [
    { role: 'system', content: GRAMMAR_SYSTEM_PROMPT },
    { role: 'user', content: userContent },
  ];
}

/** 仅用于在 2xx 输出不合法后追加一次纠错；最多调用一次。 */
export function buildGrammarCorrectionMessages(
  text: string,
  previousContent: string,
  errorMessage: string,
): GrammarMessage[] {
  return [
    ...buildGrammarMessages(text),
    { role: 'assistant', content: previousContent },
    {
      role: 'user',
      content:
        `上一个回答未通过校验：${errorMessage}。请只修正违规的标签或区间并重新输出完整 JSON；` +
        `tag 只能是 ${GRAMMAR_TAGS.join('、')}；start/end 只能使用边界整数。不要输出解释。`,
    },
  ];
}
