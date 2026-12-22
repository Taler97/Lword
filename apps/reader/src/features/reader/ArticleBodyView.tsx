import type { RefObject } from 'react';
import type { ArticleBody } from '../../types';

interface ArticleBodyViewProps {
  body: ArticleBody;
  rootRef: RefObject<HTMLDivElement | null>;
  onSelectionEnd?: () => void;
  className?: string;
}

/**
 * The real L0 document. Sentence text lives directly in `data-l0-body` as one
 * text node so native Range offsets and grammar (UTF-16) offsets agree.
 */
export function ArticleBodyView({
  body,
  rootRef,
  onSelectionEnd,
  className = 'article-body',
}: ArticleBodyViewProps) {
  return (
    <div
      ref={rootRef}
      className={className}
      lang="en"
      onMouseUp={onSelectionEnd}
      onKeyUp={onSelectionEnd}
    >
      {body.paragraphs.map((paragraph, paraIdx) => (
        <p key={paraIdx} data-para={paraIdx}>
          {paragraph.sentences.map((sentence, sentenceIdx) => (
            <span key={sentenceIdx} data-sentence={sentenceIdx}>
              <span data-l0-body="">{sentence.text}</span>
              {sentenceIdx < paragraph.sentences.length - 1 ? ' ' : null}
            </span>
          ))}
        </p>
      ))}
    </div>
  );
}
