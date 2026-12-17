import { describe, expect, it } from 'vitest';
import {
  buildAnchorForParagraph,
  buildAnchorForSentence,
  mapLabelToArticleRanges,
  normalizeSelection,
  readGrammarText,
} from './anchor';
import { clone, firstParagraphAnchor, firstSentenceAnchor, testBody } from '../test/fixtures';

describe('readGrammarText', () => {
  it('returns one sentence verbatim and never trims or pads it', () => {
    const body = clone(testBody);
    body.paragraphs[0].sentences[0].text = '  Leading and trailing.  ';
    const result = readGrammarText(
      body,
      buildAnchorForSentence(body, 0, 0)!,
    );
    expect(result?.text).toBe('  Leading and trailing.  ');
    expect(result?.segments).toEqual([
      expect.objectContaining({
        para_idx: 0,
        sentence_idx: 0,
        offset_start: 0,
        offset_end: '  Leading and trailing.  '.length,
        text_start: 0,
      }),
    ]);
  });

  it('concatenates the whole paragraph raw, with no invented spaces or separators', () => {
    const result = readGrammarText(testBody, buildAnchorForParagraph(testBody, 0)!);
    expect(result?.text).toBe('Alpha one jumps over.Beta two is here.');
    expect(result?.segments).toHaveLength(2);
    expect(result?.segments.map((segment) => segment.text_start)).toEqual([0, 21]);
  });

  it('round-trips an exact sentence slice and a paragraph spanning paragraphs', () => {
    const sentence = readGrammarText(testBody, firstSentenceAnchor);
    expect(sentence?.text).toBe(testBody.paragraphs[0].sentences[0].text);

    const across = readGrammarText(testBody, {
      start: { para_idx: 0, sentence_idx: 1, offset: 5 },
      end: { para_idx: 1, sentence_idx: 0, offset: 5 },
    });
    expect(across?.text).toBe('two is here.Gamma');
    expect(across?.segments.map((segment) => segment.para_idx)).toEqual([0, 1]);
  });

  it('returns null for an invalid or reversed anchor', () => {
    expect(
      readGrammarText(testBody, {
        start: { para_idx: 0, sentence_idx: 0, offset: 0 },
        end: { para_idx: 9, sentence_idx: 0, offset: 0 },
      }),
    ).toBeNull();
    expect(
      readGrammarText(testBody, {
        start: { para_idx: 0, sentence_idx: 1, offset: 0 },
        end: { para_idx: 0, sentence_idx: 0, offset: 1 },
      }),
    ).toBeNull();
  });
});

describe('normalizeSelection', () => {
  it('expands any partial selection inside one sentence to that whole sentence', () => {
    const result = normalizeSelection(testBody, {
      start: { para_idx: 0, sentence_idx: 0, offset: 6 },
      end: { para_idx: 0, sentence_idx: 0, offset: 9 },
    });
    expect(result).toEqual({
      kind: 'sentence',
      anchor: firstSentenceAnchor,
      text: 'Alpha one jumps over.',
      wasWhole: false,
    });
  });

  it('reports wasWhole for a native selection that already covers the sentence', () => {
    const result = normalizeSelection(testBody, {
      start: firstSentenceAnchor.start,
      end: firstSentenceAnchor.end,
    });
    expect(result.kind).toBe('sentence');
    expect(result.kind !== 'empty' && result.kind !== 'cross-paragraph' && result.wasWhole).toBe(true);
  });

  it('expands a multi-sentence selection within one paragraph to the whole paragraph', () => {
    const result = normalizeSelection(testBody, {
      start: { para_idx: 0, sentence_idx: 0, offset: 10 },
      end: { para_idx: 0, sentence_idx: 1, offset: 4 },
    });
    expect(result).toEqual({
      kind: 'paragraph',
      anchor: firstParagraphAnchor,
      text: 'Alpha one jumps over.Beta two is here.',
      wasWhole: false,
    });
  });

  it('normalizes reversed logical endpoints before choosing the unit', () => {
    const result = normalizeSelection(testBody, {
      start: { para_idx: 0, sentence_idx: 1, offset: 4 },
      end: { para_idx: 0, sentence_idx: 0, offset: 10 },
    });
    expect(result.kind).toBe('paragraph');
  });

  it('rejects a cross-paragraph selection with a prompt and no invented anchor', () => {
    const result = normalizeSelection(testBody, {
      start: { para_idx: 0, sentence_idx: 1, offset: 2 },
      end: { para_idx: 1, sentence_idx: 0, offset: 3 },
    });
    expect(result.kind).toBe('cross-paragraph');
    expect(result.kind === 'cross-paragraph' && result.message).toContain('跨段');
    expect('anchor' in result).toBe(false);
  });

  it('does not normalize an empty or out-of-bounds selection', () => {
    expect(
      normalizeSelection(testBody, {
        start: { para_idx: 0, sentence_idx: 0, offset: 2 },
        end: { para_idx: 0, sentence_idx: 0, offset: 2 },
      }),
    ).toEqual({ kind: 'empty' });
    expect(
      normalizeSelection(testBody, {
        start: { para_idx: 0, sentence_idx: 0, offset: 0 },
        end: { para_idx: 9, sentence_idx: 0, offset: 1 },
      }),
    ).toEqual({ kind: 'empty' });
  });
});

describe('mapLabelToArticleRanges', () => {
  it('maps a label relative to item.text back into one sentence', () => {
    const text = readGrammarText(testBody, firstParagraphAnchor)!.text;
    const start = text.indexOf('jumps');
    const ranges = mapLabelToArticleRanges(testBody, firstParagraphAnchor, {
      start,
      end: start + 'jumps'.length,
    });
    expect(ranges).toEqual([
      { para_idx: 0, sentence_idx: 0, char_start: 10, char_end: 15 },
    ]);
  });

  it('splits a label that crosses sentence boundaries at the exact article offsets', () => {
    const text = readGrammarText(testBody, firstParagraphAnchor)!.text;
    const start = text.indexOf('over.Beta');
    const ranges = mapLabelToArticleRanges(testBody, firstParagraphAnchor, {
      start,
      end: start + 'over.Beta'.length,
    });
    expect(ranges).toEqual([
      { para_idx: 0, sentence_idx: 0, char_start: 16, char_end: 21 },
      { para_idx: 0, sentence_idx: 1, char_start: 0, char_end: 4 },
    ]);
    expect(
      ranges
        .map((range) =>
          testBody.paragraphs[range.para_idx].sentences[range.sentence_idx].text.slice(
            range.char_start,
            range.char_end,
          ),
        )
        .join(''),
    ).toBe('over.Beta');
  });

  it('maps labels at both sentence edges without leaking the boundary', () => {
    const text = readGrammarText(testBody, firstParagraphAnchor)!.text;
    expect(
      mapLabelToArticleRanges(testBody, firstParagraphAnchor, {
        start: 16,
        end: text.length,
      }),
    ).toEqual([
      { para_idx: 0, sentence_idx: 0, char_start: 16, char_end: 21 },
      { para_idx: 0, sentence_idx: 1, char_start: 0, char_end: 17 },
    ]);
  });

  it('returns [] for an invalid, empty, reversed, or out-of-range label', () => {
    expect(
      mapLabelToArticleRanges(testBody, firstParagraphAnchor, { start: -1, end: 2 }),
    ).toEqual([]);
    expect(
      mapLabelToArticleRanges(testBody, firstParagraphAnchor, { start: 4, end: 4 }),
    ).toEqual([]);
    expect(
      mapLabelToArticleRanges(testBody, firstParagraphAnchor, { start: 8, end: 4 }),
    ).toEqual([]);
    expect(
      mapLabelToArticleRanges(testBody, firstParagraphAnchor, { start: 0, end: 999 }),
    ).toEqual([]);
    expect(
      mapLabelToArticleRanges(testBody, firstParagraphAnchor, {
        start: 0.5,
        end: 2,
      }),
    ).toEqual([]);
  });
});
