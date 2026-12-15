/** 预计阅读时长：ceil(word_count / READING_WPM)，至少 1 分钟（空文章给 0）。 */
export function estimatedMinutes(wordCount: number, wpm: number): number {
  if (wordCount <= 0) {
    return 0;
  }
  if (wpm <= 0) {
    throw new Error('wpm must be positive');
  }
  return Math.max(1, Math.ceil(wordCount / wpm));
}
