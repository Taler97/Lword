import type { CanvasAnnotation, CanvasRangeAnchor, GrammarAnchor } from '../../types';
import type { ArticleBody } from '../../types';

const TYPE_LABELS: Record<string, string> = {
  highlight: '高亮',
  underline: '下划线',
  circle: '圈选',
  note: '笔记',
  connector: '连线',
  pen: '画笔',
};

export function annotationTypeLabel(type: string): string {
  return TYPE_LABELS[type] ?? '标注';
}

function rangeText(body: ArticleBody, range: CanvasRangeAnchor | undefined): string | null {
  if (!range) return null;
  const sentence = body.paragraphs[range.para_idx]?.sentences[range.sentence_idx];
  if (!sentence) return null;
  const start = Math.max(0, Math.min(sentence.text.length, range.char_start));
  const end = Math.max(start, Math.min(sentence.text.length, range.char_end));
  return sentence.text.slice(start, end);
}

function location(range: CanvasRangeAnchor | undefined): string {
  if (!range) return '位置未知';
  return `第 ${range.para_idx + 1} 段第 ${range.sentence_idx + 1} 句`;
}

export function describeAnnotation(body: ArticleBody, annotation: CanvasAnnotation): string {
  const type = annotationTypeLabel(annotation.type);
  if (annotation.type === 'note') {
    return `笔记：${annotation.text ?? ''}`;
  }
  if (annotation.type === 'pen') {
    return `画笔轨迹（${annotation.points?.length ?? 0} 个锚点）`;
  }
  if (annotation.type === 'connector') {
    return `连线：${rangeText(body, annotation.from)?.trim() || location(annotation.from)} → ${
      rangeText(body, annotation.to)?.trim() || location(annotation.to)
    }`;
  }
  const range = annotation.range ?? annotation.anchor;
  const text = rangeText(body, range);
  return `${type}：${text && text.trim() ? text.trim() : location(range)}`;
}

export function shortAnnotationDescription(body: ArticleBody, annotation: CanvasAnnotation): string {
  const full = describeAnnotation(body, annotation);
  return full.length > 36 ? `${full.slice(0, 36)}…` : full;
}

export function shortAnchorText(body: ArticleBody, anchor: GrammarAnchor | undefined): string {
  if (!anchor) return '';
  const first = body.paragraphs[anchor.start.para_idx]?.sentences[anchor.start.sentence_idx];
  const last = body.paragraphs[anchor.end.para_idx]?.sentences[anchor.end.sentence_idx];
  if (!first || !last) return '';
  if (
    anchor.start.para_idx === anchor.end.para_idx &&
    anchor.start.sentence_idx === anchor.end.sentence_idx
  ) {
    return first.text.slice(anchor.start.offset, anchor.end.offset);
  }
  return `${first.text.slice(anchor.start.offset)} … ${last.text.slice(0, anchor.end.offset)}`;
}
