import type { CanvasColor } from '../types';

export const CANVAS_COLORS: CanvasColor[] = [
  'yellow',
  'green',
  'blue',
  'pink',
  'purple',
  'red',
  'orange',
];

export const CANVAS_COLOR_LABELS: Record<CanvasColor, string> = {
  yellow: '黄色',
  green: '绿色',
  blue: '蓝色',
  pink: '粉色',
  purple: '紫色',
  red: '红色',
  orange: '橙色',
};

export const CANVAS_COLOR_HEX: Record<CanvasColor, string> = {
  yellow: '#f2c14e',
  green: '#68bf8b',
  blue: '#6aa7e8',
  pink: '#e99ab6',
  purple: '#b199e6',
  red: '#ec7b7b',
  orange: '#f3a35c',
};

const TAG_PALETTE = [
  '#2f6fdf',
  '#d9534f',
  '#b7791f',
  '#7c5cd6',
  '#188a80',
  '#c05a91',
  '#3e8e5a',
  '#8a5a3c',
  '#4573b8',
  '#a34363',
];

/** Deterministic tag colour; tag text is always shown in the cards. */
export function grammarTagColor(tag: string): string {
  let hash = 0;
  for (let i = 0; i < tag.length; i += 1) {
    hash = (hash * 31 + tag.charCodeAt(i)) >>> 0;
  }
  return TAG_PALETTE[hash % TAG_PALETTE.length];
}
