/**
 * 词表 + 输出结构 + system prompt + 模型 ID 的唯一版本入口。
 * 任一改变必须提升 parserVersion；不能只通过环境变量换模型。
 */
import {
  GRAMMAR_LOGIC_TAGS,
  GRAMMAR_TAGS,
  grammarBoundaryOffsets,
  scanGrammarWordTokens,
} from './grammar.js';

export const GRAMMAR_PARSER = {
  parserVersion: 'grammar-v3',
  promptVersion: 'prompt-v3',
  schemaVersion: 'schema-v2',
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
  'JSON 必须恰好包含 translation_zh 和 structure，不得再输出 labels 或其它字段：',
  '{"translation_zh":"完整中文翻译","structure":{"trunk":[{"start":0,"end":10},{"start":21,"end":30}],"predicates":[{"start":21,"end":30}],"modifiers":[{"start":11,"end":20,"tag":"定语从句","attach_to":{"start":0,"end":10}}]}}',
  '示例中的数字只示意字段关系，不是本题下标；translation_zh 是这段英文的完整中文翻译，不能为空。',
  'structure 恰好包含 trunk、predicates、modifiers 三个数组。',
  'trunk 是主干：按阅读顺序列出主干的非连续文本块；不要把修饰语塞进 trunk，也不要为了连续而复制或补写原文。',
  'trunk 至少一个 span；trunk 的各 span 互不重叠。',
  'predicates 是句中全部谓语动词，包含助动词、情态动词或系动词在内的完整谓语块（例如 was recommended 视为一体），按阅读顺序排列且互不重叠。',
  '每个 predicate 必须完整落在某个 trunk 或 modifier 的 span 内。',
  'modifiers 是全部修饰成分。每个 modifier 必须恰好包含 start、end、tag、attach_to，且只有在 tag 为「状语从句」时才可包含可选的 logic。',
  'modifier 的 tag 只能取以下 14 个标签：主语、谓语、宾语、定语、状语、补语、表语、系动词、主语从句、宾语从句、表语从句、同位语从句、定语从句、状语从句。',
  '不要使用「从句」「短语」「直接宾语」「间接宾语」等词表之外的泛化名称。',
  '每个 modifier 的 attach_to 是一个 {start,end} 对象：指向这个修饰所附着的主干文本块（可等于一个 trunk span，也可以是其中一个连续片段）；必须完全落在一个 trunk span 内。',
  '本版只支持一层挂载：attach_to 不得指向另一个 modifier 的文本。',
  '状语从句的 logic 用来标明逻辑关系，只能取以下值之一，没把握时省略：原因、时间、条件、让步、目的、结果、方式、比较、地点。不是状语从句时不得出现 logic。',
  'start 和 end 是相对于所选英文的 UTF-16 偏移量，左闭右开，0 <= start < end <= 文本长度；start 指向第一个可见词的词首，end 紧贴最后一个词的词尾。',
  '区间不能有前导或尾随空白，不能切开英文单词或 UTF-16 代理对；start 必须是一个词元的起点，end 必须是一个词元的终点。',
  'modifier 之间互不重叠，modifier 不与任何 trunk span 重叠，也不能等于自己的 attach_to。',
  '所有英文词元都必须被至少一个 trunk span 或 modifier span 完整覆盖；空白和标点可以不在任何 span 内。',
  'trunk、predicates、modifiers 三个数组合计最多 200 项。',
  '为避免下标错误，用户消息会附带原文和词元的 UTF-16 下标表。',
  '所有 start 和 end 只能从给出的边界整数中选取；start 选词元起点，end 选词元终点，不要自己重新数下标。',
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
        `上一个回答未通过校验：${errorMessage}。请只修正违规的 structure 或区间并重新输出完整 JSON；` +
        `tag 只能是 ${GRAMMAR_TAGS.join('、')}；logic 只能是 ${GRAMMAR_LOGIC_TAGS.join('、')}；` +
        'start/end 只能使用边界整数，且必须分别是词元的起点和终点。不要输出解释。',
    },
  ];
}